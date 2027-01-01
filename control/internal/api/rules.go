package api

import (
	"errors"
	"net/http"
	"slices"

	"blood-mqtt/control/internal/rules"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

// ruleRoutes serves the rules and the SQL tester.
func (a *Server) ruleRoutes(handle func(string, http.HandlerFunc), list func(string, func() any)) {
	c := a.Control
	list("/api/rules", func() any { return c.Engine.Views() })
	handle("POST /api/rules", func(w http.ResponseWriter, r *http.Request) { a.saveRule(w, r, "") })
	handle("POST /api/rules/test", a.testRule)
	handle("PUT /api/rules/{id}", func(w http.ResponseWriter, r *http.Request) { a.saveRule(w, r, r.PathValue("id")) })
	handle("DELETE /api/rules/{id}", func(w http.ResponseWriter, r *http.Request) {
		c.RulesMu.Lock()
		defer c.RulesMu.Unlock()
		a.update(w, 204, func(s *store.State) error {
			n := len(s.Rules)
			s.Rules = slices.DeleteFunc(s.Rules, func(o rules.Rule) bool { return o.ID == r.PathValue("id") })
			if n == len(s.Rules) {
				return notFound("rule")
			}
			return nil
		}, func() { _ = c.Engine.SetRules(c.Store.Get().Rules) })
	})
}

// schemaRoutes serves the schema registry.
func (a *Server) schemaRoutes(handle func(string, http.HandlerFunc), list func(string, func() any)) {
	c := a.Control
	list("/api/schemas", func() any { return c.Schemas.List() })
	saveSchemas := func(list []rules.Schema) error {
		return c.Store.Update(func(s *store.State) error { s.Schemas = list; return nil })
	}
	handle("POST /api/schemas", func(w http.ResponseWriter, r *http.Request) {
		if x, ok := read[rules.Schema](w, r); ok {
			if err := c.Schemas.Put(x, saveSchemas); err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, 201, x)
		}
	})
	handle("DELETE /api/schemas/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		c.RulesMu.Lock()
		defer c.RulesMu.Unlock()
		for _, rule := range c.Store.Get().Rules {
			if rule.Schema == name {
				writeError(w, 409, "in_use", "rule "+rule.ID+" uses this schema")
				return
			}
		}
		err := c.Schemas.Delete(name, saveSchemas)
		switch {
		case errors.Is(err, rules.ErrNoSchema):
			fail(w, notFound("schema"))
		case err != nil:
			fail(w, err)
		default:
			w.WriteHeader(204)
		}
	})
}

func (a *Server) saveRule(w http.ResponseWriter, r *http.Request, id string) {
	c := a.Control
	rule, ok := read[rules.Rule](w, r)
	if !ok {
		return
	}
	creating := id == ""
	if !creating {
		rule.ID = id
	} else if rule.ID == "" {
		rule.ID = types.NewID("rule-")
	}
	c.RulesMu.Lock()
	defer c.RulesMu.Unlock()
	err := c.CheckRule(rule)
	if err == nil {
		err = c.Store.Update(func(s *store.State) error {
			i := slices.IndexFunc(s.Rules, func(o rules.Rule) bool { return o.ID == rule.ID })
			switch {
			case creating && i >= 0:
				return httpError{409, "name_taken", "a rule with this id already exists"}
			case !creating && i < 0:
				return notFound("rule")
			case creating:
				s.Rules = append(s.Rules, rule)
			default:
				s.Rules[i] = rule
			}
			return nil
		})
	}
	if err == nil {
		err = c.Engine.SetRules(c.Store.Get().Rules)
	}
	if err != nil {
		fail(w, err)
		return
	}
	status := 200
	if creating {
		status = 201
	}
	writeJSON(w, status, rule)
}

// testRule runs a statement on a sample; nothing is sent anywhere.
func (a *Server) testRule(w http.ResponseWriter, r *http.Request) {
	in, ok := read[rules.TestInput](w, r)
	if !ok {
		return
	}
	answer, code, err := rules.TestStatement(in, a.Control.Schemas)
	if err != nil {
		writeError(w, 422, code, err.Error())
		return
	}
	writeJSON(w, 200, answer)
}
