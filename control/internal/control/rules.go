package control

import (
	"errors"
	"slices"

	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/rules"
)

// CheckRule is rules.CheckRule plus that the schema and bridges it names exist.
func (p *Plane) CheckRule(r rules.Rule) error {
	if err := rules.CheckRule(r); err != nil {
		return err
	}
	if r.Schema != "" && !p.Schemas.Has(r.Schema) {
		return errors.New("there is no schema " + r.Schema)
	}
	for _, a := range slices.Concat(r.Actions, r.Fallback) {
		if _, ok := p.manager.View(a.Bridge); a.Type == "bridge" && !ok {
			return errors.New("there is no bridge " + a.Bridge)
		}
	}
	return nil
}

// WithRoutes adds to each connector the rules that send to it.
func (p *Plane) WithRoutes(views []connectors.BridgeView) []connectors.BridgeView {
	for _, r := range p.Store.Get().Rules {
		q, err := rules.ParseSQL(r.SQL)
		if err != nil {
			continue
		}
		for i := range views {
			sends := func(a rules.Action) bool { return a.Type == "bridge" && a.Bridge == views[i].Name }
			direct := slices.ContainsFunc(r.Actions, sends)
			if direct || slices.ContainsFunc(r.Fallback, sends) {
				views[i].Routes = append(views[i].Routes, connectors.Route{Rule: r.ID, Topics: q.From, Enabled: r.Enabled, Fallback: !direct})
			}
		}
	}
	return views
}

// BridgeInUse names a rule that routes to the bridge.
func (p *Plane) BridgeInUse(name string) (string, bool) {
	for _, r := range p.Store.Get().Rules {
		for _, a := range slices.Concat(r.Actions, r.Fallback) {
			if a.Type == "bridge" && a.Bridge == name {
				return r.ID, true
			}
		}
	}
	return "", false
}
