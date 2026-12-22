package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/SweenLab/proxbottom/internal/hosts"
)

// CalendarRule uses local wall-clock times. Weekdays follow Go/JavaScript:
// Sunday=0, Monday=1, through Saturday=6.
type CalendarRule struct {
	Mode     string   `json:"mode"`
	Weekdays []int    `json:"weekdays"`
	Times    []string `json:"times"`
	Timezone string   `json:"timezone"`
}

type Schedule struct {
	Host    string `json:"host"`
	Project string `json:"project"`
	Hours   int    `json:"interval_hours,omitempty"`
	Next    int64  `json:"next_at"`
	CalendarRule
}

func (m Manager) ScheduleTimezone() string {
	if m.ScheduleLocation == nil {
		return "UTC"
	}
	return m.ScheduleLocation.String()
}

// Validate and normalize; timezone is chosen by the server, not the client.
func (r CalendarRule) normalized() (CalendarRule, error) {
	switch r.Mode {
	case "daily":
		if len(r.Weekdays) != 0 {
			return r, errors.New("daily schedules do not select weekdays")
		}
	case "weekly":
		if len(r.Weekdays) != 1 || len(r.Times) != 1 {
			return r, errors.New("weekly schedules require one weekday and one time")
		}
	case "specific":
		if len(r.Weekdays) == 0 || len(r.Weekdays) > 7 {
			return r, errors.New("choose at least one weekday")
		}
	default:
		return r, errors.New("choose daily, weekly or specific days")
	}
	if len(r.Times) == 0 || len(r.Times) > 1440 {
		return r, errors.New("choose at least one update time")
	}
	weekdays := append([]int{}, r.Weekdays...)
	sort.Ints(weekdays)
	for i, day := range weekdays {
		if day < 0 || day > 6 || (i > 0 && weekdays[i-1] == day) {
			return r, errors.New("weekdays must be distinct values between Sunday and Saturday")
		}
	}
	times := append([]string{}, r.Times...)
	sort.Strings(times)
	for i, value := range times {
		parsed, err := time.Parse("15:04", value)
		if err != nil || len(value) != 5 || parsed.Format("15:04") != value {
			return r, errors.New("each update time must be a valid hour and minute")
		}
		if i > 0 && times[i-1] == value {
			return r, errors.New("choose different update times")
		}
	}
	if r.Timezone == "" {
		return r, errors.New("schedule timezone is missing")
	}
	if _, err := time.LoadLocation(r.Timezone); err != nil {
		return r, errors.New("invalid schedule timezone")
	}
	r.Weekdays, r.Times = weekdays, times
	return r, nil
}

// firstWallTime identifies the first actual occurrence of a wall-clock time on
// a local date. Nonexistent spring-forward times are skipped; an ambiguous
// fall-back time occurs only once, at the earlier occurrence.
func firstWallTime(day time.Time, hour, minute int, loc *time.Location) (time.Time, bool) {
	wall := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, time.UTC)
	local := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, loc)
	var earliest time.Time
	for _, probe := range []time.Time{local.Add(-24 * time.Hour), local, local.Add(24 * time.Hour)} {
		_, offset := probe.Zone()
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		c := candidate.In(loc)
		if c.Year() == day.Year() && c.Month() == day.Month() && c.Day() == day.Day() && c.Hour() == hour && c.Minute() == minute && (earliest.IsZero() || candidate.Before(earliest)) {
			earliest = candidate
		}
	}
	return earliest, !earliest.IsZero()
}

// nextAfter uses the configured calendar, not an interval from the previous
// completion. The 15-day window includes the next week if a DST gap skips a
// matching weekday/time.
func (r CalendarRule) nextAfter(after time.Time) (time.Time, error) {
	r, err := r.normalized()
	if err != nil {
		return time.Time{}, err
	}
	loc, err := time.LoadLocation(r.Timezone)
	if err != nil {
		return time.Time{}, err
	}
	local := after.In(loc)
	date := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	var active [7]bool
	for _, day := range r.Weekdays {
		active[day] = true
	}
	for i := 0; i < 15; i++ {
		day := date.AddDate(0, 0, i)
		if r.Mode != "daily" && !active[day.Weekday()] {
			continue
		}
		for _, value := range r.Times {
			t, _ := time.Parse("15:04", value)
			candidate, ok := firstWallTime(day, t.Hour(), t.Minute(), loc)
			if ok && candidate.After(after) {
				return candidate, nil
			}
		}
	}
	return time.Time{}, errors.New("could not find next calendar occurrence")
}

func (m Manager) SetSchedule(ctx context.Context, h hosts.Host, project string, rule *CalendarRule) error {
	if rule == nil {
		_, err := m.Store.DB.ExecContext(ctx, "DELETE FROM schedules WHERE host_id=? AND project=?", h.ID, project)
		return err
	}
	chosen := *rule
	chosen.Timezone = m.ScheduleTimezone()
	chosen, err := chosen.normalized()
	if err != nil {
		return err
	}
	next, err := chosen.nextAfter(time.Now())
	if err != nil {
		return err
	}
	c, err := m.approved(ctx, h, project)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	calendar, err := json.Marshal(chosen)
	if err != nil {
		return err
	}
	result, err := m.Store.DB.ExecContext(ctx, `INSERT INTO schedules(host_id,project,interval_hours,next_at,calendar)
 SELECT ?,?,0,?,? WHERE EXISTS(SELECT 1 FROM compose_overrides WHERE host_id=? AND project=? AND config=?)
 ON CONFLICT(host_id,project) DO UPDATE SET interval_hours=0,next_at=excluded.next_at,calendar=excluded.calendar`,
		h.ID, project, next.Unix(), string(calendar), h.ID, project, string(raw))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("Compose context changed; review it and retry")
	}
	return nil
}

func (m Manager) Schedules(ctx context.Context) ([]Schedule, error) {
	rows, err := m.Store.DB.QueryContext(ctx, `SELECT h.name,s.project,s.interval_hours,s.next_at,s.calendar
 FROM schedules s JOIN hosts h ON h.id=s.host_id ORDER BY h.name,s.project`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		var s Schedule
		var calendar string
		if err := rows.Scan(&s.Host, &s.Project, &s.Hours, &s.Next, &calendar); err != nil {
			return nil, err
		}
		if calendar == "" {
			s.Mode = "interval"
			s.Weekdays = []int{}
			s.Times = []string{}
		} else if err := json.Unmarshal([]byte(calendar), &s.CalendarRule); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// tickSchedules is transactional. Enqueue at most one due job and move the
// next occurrence to the future. Preserve legacy intervals without changing
// their timing; no catch-up burst after downtime.
func (m Manager) tickSchedules(ctx context.Context, now int64) error {
	tx, err := m.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT s.host_id,s.project,s.interval_hours,s.calendar,COALESCE(o.config,'')
 FROM schedules s LEFT JOIN compose_overrides o ON o.host_id=s.host_id AND o.project=s.project WHERE s.next_at<=? AND NOT EXISTS(SELECT 1 FROM lxc_deletions d WHERE d.ssh_host_id=s.host_id)`, now)
	if err != nil {
		return err
	}
	type due struct {
		id, project, calendar, raw string
		hours                      int
	}
	var all []due
	for rows.Next() {
		var s due
		if err := rows.Scan(&s.id, &s.project, &s.hours, &s.calendar, &s.raw); err != nil {
			rows.Close()
			return err
		}
		all = append(all, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, s := range all {
		var c hosts.ComposeContext
		if json.Unmarshal([]byte(s.raw), &c) != nil || !c.Valid() || !c.EnvContextKnown || c.Source != "manual" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM schedules WHERE host_id=? AND project=?", s.id, s.project); err != nil {
				return err
			}
			continue
		}
		var next int64
		if s.calendar == "" {
			next = now + int64(s.hours)*3600
		} else {
			var rule CalendarRule
			if err := json.Unmarshal([]byte(s.calendar), &rule); err != nil {
				return fmt.Errorf("invalid saved schedule: %w", err)
			}
			future, err := rule.nextAfter(time.Unix(now, 0))
			if err != nil {
				return fmt.Errorf("invalid saved schedule: %w", err)
			}
			next = future.Unix()
		}
		// Skip an occurrence when the same stack already has a pending update.
		_, err := tx.ExecContext(ctx, `INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at)
  SELECT ?,?,?,'scheduled','queued',? WHERE NOT EXISTS(SELECT 1 FROM update_jobs WHERE host_id=? AND (project=? OR project='@host') AND status IN ('queued','running'))`, s.id, s.project, s.raw, now, s.id, s.project)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE schedules SET next_at=? WHERE host_id=? AND project=?", next, s.id, s.project); err != nil {
			return err
		}
	}
	return tx.Commit()
}
