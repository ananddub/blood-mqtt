package api

import (
	"errors"
	"net/http"
	"slices"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/rules"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

// ruleRoutes serves the rules and the SQL tester.
func (a *Server) ruleRoutes(r routes) {
	p := a.Control
	r.list("/rules", func() any { return p.Engine.Views() })
	r.post("/rules", func(c echo.Context) error { return a.saveRule(c, "") })
	r.post("/rules/test", a.testRule)
	r.put("/rules/:id", func(c echo.Context) error { return a.saveRule(c, c.Param("id")) })
	r.delete("/rules/:id", func(c echo.Context) error {
		p.RulesMu.Lock()
		defer p.RulesMu.Unlock()
		if err := a.update(func(s *store.State) error {
			n := len(s.Rules)
			s.Rules = slices.DeleteFunc(s.Rules, func(o rules.Rule) bool { return o.ID == c.Param("id") })
			if n == len(s.Rules) {
				return notFound("rule")
			}
			return nil
		}, func() { _ = p.Engine.SetRules(p.Store.Get().Rules) }); err != nil {
			return err
		}
		return c.NoContent(http.StatusNoContent)
	})
}

// schemaRoutes serves the schema registry.
func (a *Server) schemaRoutes(r routes) {
	p := a.Control
	r.list("/schemas", func() any { return p.Schemas.List() })
	saveSchemas := func(list []rules.Schema) error {
		return p.Store.Update(func(s *store.State) error { s.Schemas = list; return nil })
	}
	r.post("/schemas", func(c echo.Context) error {
		x, err := read[rules.Schema](c)
		if err != nil {
			return err
		}
		if err := p.Schemas.Put(x, saveSchemas); err != nil {
			return invalid(err)
		}
		return c.JSON(http.StatusCreated, x)
	})
	r.delete("/schemas/:name", func(c echo.Context) error {
		name := c.Param("name")
		p.RulesMu.Lock()
		defer p.RulesMu.Unlock()
		for _, rule := range p.Store.Get().Rules {
			if rule.Schema == name {
				return httpError{409, "in_use", "rule " + rule.ID + " uses this schema"}
			}
		}
		err := p.Schemas.Delete(name, saveSchemas)
		switch {
		case errors.Is(err, rules.ErrNoSchema):
			return notFound("schema")
		case err != nil:
			return invalid(err)
		}
		return c.NoContent(http.StatusNoContent)
	})
}

// saveRule creates a rule, or replaces the one named id.
func (a *Server) saveRule(c echo.Context, id string) error {
	p := a.Control
	rule, err := read[rules.Rule](c)
	if err != nil {
		return err
	}
	creating := id == ""
	if !creating {
		rule.ID = id
	} else if rule.ID == "" {
		rule.ID = types.NewID("rule-")
	}
	p.RulesMu.Lock()
	defer p.RulesMu.Unlock()
	err = p.CheckRule(rule)
	if err == nil {
		err = p.Store.Update(func(s *store.State) error {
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
		err = p.Engine.SetRules(p.Store.Get().Rules)
	}
	if err != nil {
		return invalid(err)
	}
	status := http.StatusOK
	if creating {
		status = http.StatusCreated
	}
	return c.JSON(status, rule)
}

// testRule runs a statement on a sample; nothing is sent anywhere.
func (a *Server) testRule(c echo.Context) error {
	in, err := read[rules.TestInput](c)
	if err != nil {
		return err
	}
	answer, code, err := rules.TestStatement(in, a.Control.Schemas)
	if err != nil {
		return httpError{422, code, err.Error()}
	}
	return c.JSON(http.StatusOK, answer)
}
