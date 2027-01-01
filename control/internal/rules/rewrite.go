package rules

import (
	"errors"
	"regexp"
	"strings"

	"blood-mqtt/control/internal/types"
)

// Rewrite republishes a matching topic under a new name.
type Rewrite struct {
	ID      string `json:"id"`
	Filter  string `json:"filter" validate:"required"`
	Pattern string `json:"pattern" validate:"required"`
	Target  string `json:"target" validate:"required"` // $1, $2 name groups of Pattern
}

type compiledRewrite struct {
	Rewrite
	re *regexp.Regexp
}

func compileRewrite(r Rewrite) (compiledRewrite, error) {
	c := compiledRewrite{Rewrite: r}
	if !types.NamePattern.MatchString(r.ID) {
		return c, errors.New("the id must be 1 to 64 letters, digits, '_', '-' or '.'")
	}
	if !types.ValidFilter(r.Filter) {
		return c, errors.New("invalid topic filter")
	}
	re, err := regexp.Compile(r.Pattern)
	if err != nil || r.Pattern == "" {
		return c, errors.New("pattern must be a regular expression")
	}
	if r.Target == "" || strings.ContainsAny(r.Target, "+#") {
		return c, errors.New("the target must be a topic without wildcards")
	}
	c.re = re
	return c, nil
}

// rewrite gives the new topic, or false when the rule does not apply.
func (c compiledRewrite) rewrite(topic string) (string, bool) {
	if !types.TopicMatches(c.Filter, topic) {
		return "", false
	}
	m := c.re.FindStringSubmatchIndex(topic)
	if m == nil {
		return "", false
	}
	out := string(c.re.ExpandString(nil, c.Target, topic, m))
	return out, out != topic && types.ValidTopicName(out)
}

// CheckRewrite says why a rewrite cannot be installed.
func CheckRewrite(r Rewrite) error {
	_, err := compileRewrite(r)
	return err
}
