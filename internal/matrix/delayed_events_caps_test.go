// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"
	"time"

	"maunium.net/go/mautrix"
)

func TestParseDelayedEventsSupport(t *testing.T) {
	flags := func(names ...string) *mautrix.RespVersions {
		v := &mautrix.RespVersions{UnstableFeatures: map[string]bool{}}
		for _, n := range names {
			v.UnstableFeatures[n] = true
		}
		return v
	}
	const (
		stableCap   = `"m.delayed_events":{"max_delay_ms":86400000,"max_scheduled":10}`
		unstableCap = `"org.matrix.msc4140.delayed_events":{"max_delay_ms":3600000,"max_scheduled":2}`
	)
	day := 24 * time.Hour
	tests := []struct {
		name     string
		caps     string
		versions *mautrix.RespVersions
		want     DelayedEventsSupport
	}{
		{"nothing advertised", `{}`, nil, DelayedEventsSupport{}},
		{"bare unstable flag is the draft", `{}`, flags("org.matrix.msc4140"), DelayedEventsSupport{API: DelayedEventsLegacy}},
		{"stable flag without capability is off", `{}`, flags("org.matrix.msc4140", "org.matrix.msc4140.stable"), DelayedEventsSupport{}},
		{"stable capability", `{` + stableCap + `}`, nil, DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: day, MaxScheduled: 10}},
		{"stable capability wins", `{` + stableCap + `,` + unstableCap + `}`, flags("org.matrix.msc4140"), DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: day, MaxScheduled: 10}},
		{"unstable capability", `{` + unstableCap + `}`, flags("org.matrix.msc4140"), DelayedEventsSupport{API: DelayedEventsUnstable, MaxDelay: time.Hour, MaxScheduled: 2}},
		{"unstable capability with stable flag", `{` + unstableCap + `}`, flags("org.matrix.msc4140.stable"), DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour, MaxScheduled: 2}},
		{"zero delay turns it off", `{"m.delayed_events":{"max_delay_ms":0,"max_scheduled":10}}`, flags("org.matrix.msc4140"), DelayedEventsSupport{}},
		{"zero count turns it off", `{"m.delayed_events":{"max_delay_ms":1000,"max_scheduled":0}}`, nil, DelayedEventsSupport{}},
		{"missing limit turns it off", `{"m.delayed_events":{"max_delay_ms":1000}}`, nil, DelayedEventsSupport{}},
		{"malformed capability is off", `{"m.delayed_events":{"max_delay_ms":"soon","max_scheduled":1}}`, nil, DelayedEventsSupport{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseServerCapabilities(parseCapsJSON(t, `{"capabilities":`+tt.caps+`}`), nil, tt.versions).DelayedEvents
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseDelayedEventsSupportWithoutCapabilities(t *testing.T) {
	versions := &mautrix.RespVersions{UnstableFeatures: map[string]bool{"org.matrix.msc4140": true}}
	if got := parseServerCapabilities(nil, nil, versions).DelayedEvents; got.API != DelayedEventsLegacy {
		t.Fatalf("API = %v, want legacy", got.API)
	}
	if defaultServerCapabilities().DelayedEvents.Available() {
		t.Fatal("unknown capabilities should not offer scheduling")
	}
}

func TestDelayedEventsSupportAllowsDelay(t *testing.T) {
	limited := DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour, MaxScheduled: 1}
	legacy := DelayedEventsSupport{API: DelayedEventsLegacy}
	tests := []struct {
		name  string
		s     DelayedEventsSupport
		delay time.Duration
		want  bool
	}{
		{"unsupported", DelayedEventsSupport{}, time.Minute, false},
		{"within limit", limited, time.Hour, true},
		{"over limit", limited, time.Hour + time.Millisecond, false},
		{"zero delay", limited, 0, false},
		{"negative delay", limited, -time.Minute, false},
		{"legacy has no known limit", legacy, 30 * 24 * time.Hour, true},
	}
	for _, tt := range tests {
		if got := tt.s.AllowsDelay(tt.delay); got != tt.want {
			t.Errorf("%s: AllowsDelay(%v) = %v, want %v", tt.name, tt.delay, got, tt.want)
		}
	}
}
