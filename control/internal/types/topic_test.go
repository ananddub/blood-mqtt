package types

import (
	"testing"
)

func TestTopicMatches(t *testing.T) {
	for _, c := range []struct {
		filter, topic string
		want          bool
	}{
		{"a/b", "a/b", true}, {"a/+", "a/b", true}, {"a/+", "a/b/c", false}, {"a/#", "a", true},
		{"a/#", "a/b/c", true}, {"#", "$SYS/x", false}, {"+/x", "$SYS/x", false}, {"a", "a/b", false},
	} {
		if TopicMatches(c.filter, c.topic) != c.want {
			t.Errorf("%s ~ %s: want %v", c.filter, c.topic, c.want)
		}
	}
}
