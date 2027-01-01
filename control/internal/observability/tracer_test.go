package observability

import (
	"bytes"
	"testing"
	"time"

	"blood-mqtt/control/internal/types"
)

func TestTracerAndSlowSubscribers(t *testing.T) {
	mo := NewMonitor(&Tracer{})
	if _, err := mo.Tracer.Start("", ""); err == nil {
		t.Fatal("a trace of everything was accepted")
	}
	tr, _ := mo.Tracer.Start("c1", "")
	byTopic, _ := mo.Tracer.Start("", "a/+")
	mo.Tracer.Publish(types.Message{ClientID: "c1", Topic: "z", Payload: bytes.Repeat([]byte("x"), 1000)})
	mo.Tracer.Publish(types.Message{ClientID: "c2", Topic: "a/b"})
	got, _ := mo.Tracer.Entries(tr.ID, 0)
	if len(got) != 1 || got[0].Size != 1000 || len(got[0].Detail) != previewBytes {
		t.Fatalf("%+v", got)
	}
	if got, _ := mo.Tracer.Entries(byTopic.ID, 0); len(got) != 1 || got[0].ClientID != "c2" {
		t.Fatalf("%+v", got)
	}
	for range traceKeep + 10 {
		mo.Tracer.Publish(types.Message{ClientID: "c1", Topic: "z"})
	}
	if got, _ := mo.Tracer.Entries(tr.ID, 0); len(got) != traceKeep {
		t.Fatal(len(got))
	}
	now := time.Now()
	sample := func(queued uint64) brokerSample {
		return brokerSample{Clients: []seenClient{{ClientID: "c1", Queued: queued}}}
	}
	mo.Observe(sample(5), now)
	if len(mo.Slow()) != 0 {
		t.Fatal("one busy sample is not slowness")
	}
	mo.Observe(sample(9), now.Add(sampleEvery))
	if s := mo.Slow(); len(s) != 1 || !s[0].Active || s[0].PeakQueued != 9 || s[0].BacklogSeconds < 2 {
		t.Fatalf("%+v", s)
	}
	mo.Observe(sample(0), now.Add(2*sampleEvery))
	if s := mo.Slow(); len(s) != 1 || s[0].Active {
		t.Fatalf("%+v", s)
	}
	mo.Observe(brokerSample{}, now.Add(time.Hour))
	got, _ = mo.Tracer.Entries(tr.ID, 0)
	if last := got[len(got)-1]; last.Event != "disconnected" {
		t.Fatal(last.Event)
	}
}
