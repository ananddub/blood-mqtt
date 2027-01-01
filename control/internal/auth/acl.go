package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"blood-mqtt/control/internal/redact"
	"blood-mqtt/control/internal/types"
)

type ACLRule struct {
	Who    string `json:"who" validate:"required,oneof=anyone user client"` // anyone, user, client
	Name   string `json:"name" validate:"required_unless=Who anyone"`
	Access string `json:"access" validate:"required,oneof=publish subscribe all"` // publish, subscribe, all
	Effect string `json:"effect" validate:"required,oneof=allow deny"`            // allow, deny
	Topic  string `json:"topic" validate:"required"`
}

type ACL struct {
	Fallback string    `json:"fallback" validate:"required,oneof=allow deny"`
	Rules    []ACLRule `json:"rules" validate:"max=10000,dive"`
}

func (r ACLRule) Validate() error {
	switch {
	case !slices.Contains([]string{"anyone", "user", "client"}, r.Who):
		return errors.New("who must be anyone, user or client")
	case r.Who != "anyone" && r.Name == "":
		return errors.New("a user or client rule needs a name")
	case !slices.Contains([]string{"publish", "subscribe", "all"}, r.Access):
		return errors.New("access must be publish, subscribe or all")
	case r.Effect != "allow" && r.Effect != "deny":
		return errors.New("effect must be allow or deny")
	case !types.ValidFilter(r.Topic):
		return errors.New("invalid topic filter")
	}
	return nil
}

func (a ACL) Validate() error {
	if a.Fallback != "allow" && a.Fallback != "deny" {
		return errors.New("fallback must be allow or deny")
	}
	if len(a.Rules) > 10_000 {
		return errors.New("too many rules")
	}
	for i, r := range a.Rules {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
	}
	return nil
}

// open says the rules allow everything, so the broker needs none.
func (a ACL) Open() bool { return len(a.Rules) == 0 && a.Fallback != "deny" }

// Publishes judges a publish as the broker does: the first rule that names the
// client, the access and the topic decides.
func (a ACL) Publishes(username, clientID, topic string) bool {
	for _, r := range a.Rules {
		if r.Access == "subscribe" || r.Who == "user" && r.Name != username || r.Who == "client" && r.Name != clientID {
			continue
		}
		filter, name := r.Topic, topic
		// A deny covers $-topics with a wildcard, an allow does not.
		if r.Effect == "deny" && strings.HasPrefix(name, "$") {
			filter, name = "x/"+filter, "x/"+name
			if r.Topic == "#" {
				return false
			}
		}
		if types.TopicMatches(filter, name) {
			return r.Effect == "allow"
		}
	}
	return a.Fallback != "deny"
}

// loadBackendRules reads the access rules the database backends hold.
func (a *Authenticator) LoadBackendRules(ctx context.Context, backends []Backend) ([]ACLRule, error) {
	var out []ACLRule
	for _, b := range backends {
		fail := func(err error) ([]ACLRule, error) {
			return nil, errors.New(b.Type + ": " + redact.Error(err, b.URL, nil))
		}
		switch {
		case b.Type == "postgres" && b.ACLQuery != "":
			pool, err := a.postgres(b.URL)
			if err != nil {
				return fail(err)
			}
			rows, err := pool.Query(ctx, b.ACLQuery)
			if err != nil {
				return fail(err)
			}
			for rows.Next() {
				r := ACLRule{Who: "user"}
				if err := rows.Scan(&r.Name, &r.Access, &r.Effect, &r.Topic); err != nil {
					rows.Close()
					return fail(err)
				}
				out = append(out, r)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return fail(err)
			}
		case b.Type == "redis":
			c, err := a.redis(b.URL)
			if err != nil {
				return fail(err)
			}
			prefix := redisPrefix(b) + "acl:"
			it := c.Scan(ctx, 0, prefix+"*", 500).Iterator()
			var keys []string
			for it.Next(ctx) {
				keys = append(keys, it.Val())
			}
			if err := it.Err(); err != nil {
				return fail(err)
			}
			slices.Sort(keys)
			for _, key := range slices.Compact(keys) {
				// field: topic filter, value: "allow publish", "deny all", ...
				entries, err := c.HGetAll(ctx, key).Result()
				if err != nil {
					return fail(err)
				}
				for topic, v := range entries {
					effect, access, _ := strings.Cut(v, " ")
					out = append(out, ACLRule{"user", strings.TrimPrefix(key, prefix), access, effect, topic})
				}
			}
		}
	}
	for _, r := range out {
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("a backend holds a bad rule for %q: %w", r.Name, err)
		}
	}
	return out, nil
}
