package manager

import (
	"testing"
	"time"
)

func TestCalendarNextOccurrence(t *testing.T) {
	cases := []struct {
		name        string
		rule        CalendarRule
		after, want string
	}{
		{"daily first time", CalendarRule{Mode: "daily", Times: []string{"18:00", "07:00"}, Timezone: "America/New_York"}, "2026-12-20T11:00:00Z", "2026-12-20T12:00:00Z"},
		{"daily second time", CalendarRule{Mode: "daily", Times: []string{"18:00", "07:00"}, Timezone: "America/New_York"}, "2026-12-20T12:00:00Z", "2026-12-20T23:00:00Z"},
		{"daily next day", CalendarRule{Mode: "daily", Times: []string{"18:00", "07:00"}, Timezone: "America/New_York"}, "2026-12-20T23:00:00Z", "2026-12-21T12:00:00Z"},
		{"weekly", CalendarRule{Mode: "weekly", Weekdays: []int{1}, Times: []string{"08:00"}, Timezone: "America/New_York"}, "2026-12-20T23:00:00Z", "2026-12-21T13:00:00Z"},
		{"weekly rollover", CalendarRule{Mode: "weekly", Weekdays: []int{1}, Times: []string{"08:00"}, Timezone: "America/New_York"}, "2026-12-21T13:00:00Z", "2026-12-28T13:00:00Z"},
		{"specific weekdays", CalendarRule{Mode: "specific", Weekdays: []int{5, 1}, Times: []string{"03:30", "16:00"}, Timezone: "America/New_York"}, "2026-12-21T21:00:00Z", "2026-12-25T08:30:00Z"},
		{"specific multiple times", CalendarRule{Mode: "specific", Weekdays: []int{1, 5}, Times: []string{"03:30", "16:00"}, Timezone: "America/New_York"}, "2026-12-25T08:30:00Z", "2026-12-25T21:00:00Z"},
		{"spring skipped", CalendarRule{Mode: "daily", Times: []string{"02:30"}, Timezone: "America/New_York"}, "2026-03-07T08:00:00Z", "2026-03-09T06:30:00Z"},
		{"weekly spring gap", CalendarRule{Mode: "weekly", Weekdays: []int{0}, Times: []string{"02:30"}, Timezone: "America/New_York"}, "2026-03-07T08:00:00Z", "2026-03-15T06:30:00Z"},
		{"fall first", CalendarRule{Mode: "daily", Times: []string{"01:30"}, Timezone: "America/New_York"}, "2026-11-01T05:00:00Z", "2026-11-01T05:30:00Z"},
		{"fall not repeated", CalendarRule{Mode: "daily", Times: []string{"01:30"}, Timezone: "America/New_York"}, "2026-11-01T05:31:00Z", "2026-11-02T06:30:00Z"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			after, err := time.Parse(time.RFC3339, c.after)
			if err != nil {
				t.Fatal(err)
			}
			want, err := time.Parse(time.RFC3339, c.want)
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.rule.nextAfter(after)
			if err != nil || !got.Equal(want) {
				t.Fatalf("next=%v want=%v err=%v", got, want, err)
			}
		})
	}
}

func TestCalendarValidation(t *testing.T) {
	cases := []CalendarRule{
		{Mode: "interval", Times: []string{"03:00"}},
		{Mode: "daily", Weekdays: []int{1}, Times: []string{"03:00"}},
		{Mode: "daily", Times: []string{}},
		{Mode: "daily", Times: []string{"3:00"}},
		{Mode: "daily", Times: []string{"24:00"}},
		{Mode: "daily", Times: []string{"12:60"}},
		{Mode: "daily", Times: []string{"12:00", "12:00"}},
		{Mode: "weekly", Weekdays: []int{1, 2}, Times: []string{"03:00"}},
		{Mode: "weekly", Weekdays: []int{1}, Times: []string{"03:00", "04:00"}},
		{Mode: "specific", Weekdays: []int{}, Times: []string{"03:00"}},
		{Mode: "specific", Weekdays: []int{-1}, Times: []string{"03:00"}},
		{Mode: "specific", Weekdays: []int{7}, Times: []string{"03:00"}},
		{Mode: "specific", Weekdays: []int{1, 1}, Times: []string{"03:00"}},
	}
	for _, rule := range cases {
		rule.Timezone = "UTC"
		if _, err := rule.normalized(); err == nil {
			t.Errorf("accepted invalid rule %+v", rule)
		}
	}
	for _, zone := range []string{"", "Not/AZone"} {
		if _, err := (CalendarRule{Mode: "daily", Times: []string{"03:00"}, Timezone: zone}).normalized(); err == nil {
			t.Errorf("accepted invalid timezone %q", zone)
		}
	}
}
