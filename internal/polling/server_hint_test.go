package polling

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestLoopBoundsServerHints(t *testing.T) {
	for _, tc := range []struct {
		name string
		hint int
		want time.Duration
	}{
		{"below minimum", 1, 5 * time.Second},
		{"normal", 30, 30 * time.Second},
		{"maximum", 300, 5 * time.Minute},
		{"above maximum", 301, 5 * time.Minute},
		{"maximum GraphQL Int", 2147483647, 5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				start := time.Now()
				calls := 0
				opts := Opts{BeforeFetch: func(request int, delay time.Duration) {
					wantDelay := 30 * time.Second
					if calls > 0 {
						wantDelay = tc.want
					}
					if request != calls+1 || delay != wantDelay {
						t.Errorf("request metadata = (%d, %s), want (%d, %s)", request, delay, calls+1, wantDelay)
					}
				}}
				err := Loop(ctx, opts, func(context.Context, *string, int) (Page, error) {
					calls++
					if calls == 2 {
						if elapsed := time.Since(start); elapsed != tc.want {
							t.Errorf("next request after %s, want %s", elapsed, tc.want)
						}
						cancel()
					}
					return Page{PollingDelaySecs: tc.hint}, nil
				})
				if !errors.Is(err, context.Canceled) || calls != 2 {
					t.Fatalf("Loop = %v after %d requests; want cancellation after two", err, calls)
				}
			})
		})
	}
}
