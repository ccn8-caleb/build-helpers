package workload

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestWaiter(t *testing.T) {
	type check struct {
		state   State
		summary string
		err     error
	}
	boom := errors.New("api down")
	// retry is what n failed reads in a row log.
	retry := func(n int) (log string) {
		for i := range n {
			log += fmt.Sprintf("api: couldn't read its status, trying again (%d of 5): api down\n", i+1)
		}
		return log
	}
	for _, tt := range []struct {
		name      string
		checks    []check // the last one repeats
		watch     string  // what Watch returns on its second call
		cancel    int     // end the context during this check, counted from 1
		wantErr   string
		wantLog   string
		explained bool
	}{
		{name: "completes, logging changes only", checks: []check{{InProgress, "0/2", nil}, {InProgress, "0/2", nil}, {InProgress, "1/2", nil}, {Completed, "2/2", nil}},
			wantLog: "api: 0/2\napi: 1/2\napi: 2/2\n"},
		{name: "fails", checks: []check{{InProgress, "0/2", nil}, {Failed, "rolled back", nil}},
			wantErr: "api: rolled back", wantLog: "api: 0/2\napi: rolled back\n", explained: true},
		{name: "watch gives up", checks: []check{{InProgress, "0/2", nil}}, watch: "a pod is stuck",
			wantErr: "api: a pod is stuck (0/2)", wantLog: "api: 0/2\n", explained: true},
		{name: "a failed read is tried again", checks: []check{{InProgress, "0/2", nil}, {err: boom}, {InProgress, "0/2", nil}, {Completed, "2/2", nil}},
			wantLog: "api: 0/2\n" + retry(1) + "api: 2/2\n"},
		{name: "the first read fails", checks: []check{{err: boom}, {Completed, "2/2", nil}},
			wantLog: retry(1) + "api: 2/2\n"},
		{name: "only failures in a row count", checks: []check{{err: boom}, {err: boom}, {err: boom}, {err: boom}, {InProgress, "0/2", nil},
			{err: boom}, {err: boom}, {err: boom}, {err: boom}, {Completed, "2/2", nil}},
			wantLog: retry(4) + "api: 0/2\n" + retry(4) + "api: 2/2\n"},
		{name: "reads keep failing, which isn't explained", checks: []check{{InProgress, "0/2", nil}, {err: boom}},
			wantErr: "api: couldn't read its status 5 times in a row: api down", wantLog: "api: 0/2\n" + retry(4)},
		{name: "a rollout that failed isn't tried again", checks: []check{{err: boom}, {Failed, "rolled back", nil}, {Completed, "2/2", nil}},
			wantErr: "api: rolled back", wantLog: retry(1) + "api: rolled back\n", explained: true},
		{name: "no summary, no line", checks: []check{{InProgress, "0/2", nil}, {Completed, "", nil}}, wantLog: "api: 0/2\n"},
		{name: "time runs out during the first read", checks: []check{{err: boom}}, cancel: 1,
			wantErr: "api: gave up waiting (its status was never read)", explained: true},
		{name: "time runs out between checks", checks: []check{{InProgress, "0/2", nil}}, cancel: 1,
			wantErr: "api: gave up waiting (0/2)", wantLog: "api: 0/2\n", explained: true},
		{name: "time runs out during a check", checks: []check{{InProgress, "0/2", nil}, {err: boom}}, cancel: 2,
			wantErr: "api: gave up waiting (0/2)", wantLog: "api: 0/2\n", explained: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var log bytes.Buffer
			calls, watched, explained := 0, 0, false
			poll := time.Millisecond
			if tt.cancel == 1 {
				poll = time.Hour // only the context can end it
			}
			err := Waiter{
				Name: "api", Log: &log, Poll: poll,
				Check: func(context.Context) (State, string, error) {
					c := tt.checks[min(calls, len(tt.checks)-1)]
					if calls++; calls == tt.cancel {
						cancel()
					}
					return c.state, c.summary, c.err
				},
				Watch: func(context.Context) string {
					if watched++; watched == 2 {
						return tt.watch
					}
					return ""
				},
				Explain: func() { explained = true },
			}.Wait(ctx)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.wantErr {
				t.Errorf("err = %q, want %q", got, tt.wantErr)
			}
			if log.String() != tt.wantLog {
				t.Errorf("log = %q, want %q", log.String(), tt.wantLog)
			}
			if explained != tt.explained {
				t.Errorf("explained = %v, want %v", explained, tt.explained)
			}
		})
	}
}

func TestOnce(t *testing.T) {
	var log bytes.Buffer
	o := Once{Log: &log}
	o.Print("a", "first")
	o.Print("a", "again")
	o.Print("b", 2)
	if got := log.String(); got != "  first\n  2\n" {
		t.Errorf("log = %q", got)
	}
}
