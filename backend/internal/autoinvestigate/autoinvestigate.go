// Package autoinvestigate starts investigations of fresh incidents by itself, within a quota
// (FR19, P2-14, the §21 "automatic investigation within quota" alternative). It is off unless
// switched on; it acts as one configured user, who must hold start_investigation in the incident's
// organization; it tries each incident once; and the per-organization hourly quota is checked and
// audited inside the starter's own insert transaction, so concurrent sweeps never exceed it and a
// refusal writes nothing.
package autoinvestigate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/storage"
)

// Defaults and bounds of the configuration.
const (
	DefaultMaxPerHour = 3
	MaxMaxPerHour     = 100
	DefaultLookback   = 24 * time.Hour
	MaxLookbackHours  = 168
)

var (
	// ErrNotPermitted means the configured user may not start investigations in the organization.
	ErrNotPermitted = errors.New("autoinvestigate: the configured user does not hold start_investigation")
	errQuota        = errors.New("autoinvestigate: the hourly quota is used up")
)

// Config is the monitor's configuration.
type Config struct {
	Enabled    bool
	Mode       string // reproduce_only (default) or reproduce_and_repair
	MaxPerHour int
	Lookback   time.Duration
	UserID     string
}

// ConfigFromEnv reads TM_AUTO_INVESTIGATE (off by default) and its settings; any bad value refuses.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	c := Config{Mode: "reproduce_only", MaxPerHour: DefaultMaxPerHour, Lookback: DefaultLookback}
	switch getenv("TM_AUTO_INVESTIGATE") {
	case "", "off":
		return c, nil
	case "on":
		c.Enabled = true
	default:
		return Config{}, fmt.Errorf("TM_AUTO_INVESTIGATE must be on or off, got %q", getenv("TM_AUTO_INVESTIGATE"))
	}
	if c.UserID = getenv("TM_AUTO_INVESTIGATE_USER"); c.UserID == "" {
		return Config{}, errors.New("TM_AUTO_INVESTIGATE_USER must name the user automatic investigations act as")
	}
	if m := getenv("TM_AUTO_INVESTIGATE_MODE"); m != "" {
		if m != "reproduce_only" && m != "reproduce_and_repair" {
			return Config{}, fmt.Errorf("TM_AUTO_INVESTIGATE_MODE must be reproduce_only or reproduce_and_repair, got %q", m)
		}
		c.Mode = m
	}
	if v := getenv("TM_AUTO_INVESTIGATE_MAX_PER_HOUR"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxMaxPerHour {
			return Config{}, fmt.Errorf("TM_AUTO_INVESTIGATE_MAX_PER_HOUR must be 1 to %d, got %q", MaxMaxPerHour, v)
		}
		c.MaxPerHour = n
	}
	if v := getenv("TM_AUTO_INVESTIGATE_LOOKBACK_HOURS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxLookbackHours {
			return Config{}, fmt.Errorf("TM_AUTO_INVESTIGATE_LOOKBACK_HOURS must be 1 to %d, got %q", MaxLookbackHours, v)
		}
		c.Lookback = time.Duration(n) * time.Hour
	}
	return c, nil
}

// Starter is investigation.Starter (an interface so the monitor can be wired without it in tests).
type Starter interface {
	Start(ctx context.Context, r investigation.StartRequest) (investigation.Started, error)
}

// Monitor sweeps for fresh incidents.
type Monitor struct {
	Pool    *pgxpool.Pool
	Starter Starter
	Config  Config
	Now     func() time.Time
	Log     *slog.Logger
}

func (m *Monitor) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

type candidate struct{ incident, project, org string }

// Sweep starts investigations of fresh incidents (OPEN or REOPENED, seen within the look-back,
// never investigated), oldest first, until each organization's hourly quota is used. It returns
// how many it started.
func (m *Monitor) Sweep(ctx context.Context) (int, error) {
	if !m.Config.Enabled {
		return 0, nil
	}
	now := m.now()
	rows, err := m.Pool.Query(ctx, `SELECT inc.id, inc.project_id, p.organization_id
		FROM incidents inc JOIN projects p ON p.id = inc.project_id
		WHERE inc.status IN ('OPEN', 'REOPENED') AND inc.last_seen >= $1
		  AND NOT EXISTS (SELECT 1 FROM investigations i WHERE i.incident_id = inc.id)
		ORDER BY inc.first_seen, inc.id`, now.Add(-m.Config.Lookback))
	if err != nil {
		return 0, fmt.Errorf("autoinvestigate: candidates: %w", err)
	}
	var cands []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.incident, &c.project, &c.org); err != nil {
			rows.Close()
			return 0, err
		}
		cands = append(cands, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	started := 0
	full := map[string]bool{}
	for _, c := range cands {
		if full[c.org] {
			continue
		}
		if err := m.permitted(ctx, c.org); err != nil {
			return started, err
		}
		ok, err := m.startOne(ctx, c, now)
		switch {
		case errors.Is(err, errQuota):
			full[c.org] = true
		case err != nil:
			return started, err
		case ok:
			started++
		}
	}
	return started, nil
}

// startOne starts one incident's investigation; the quota is checked inside the starter's
// transaction (admit). It reports whether this call started it.
func (m *Monitor) startOne(ctx context.Context, c candidate, now time.Time) (bool, error) {
	st, err := m.Starter.Start(ctx, investigation.StartRequest{
		ProjectID: c.project, IncidentID: c.incident, RequestedBy: m.Config.UserID,
		IdempotencyKey: "auto:" + c.incident, Mode: m.Config.Mode,
		Admit: func(ctx context.Context, tx pgx.Tx) error { return m.admit(ctx, tx, c, now) },
	})
	var active *investigation.ActiveExistsError
	switch {
	case errors.Is(err, errQuota):
		return false, errQuota
	case errors.As(err, &active):
		return false, nil // someone started one meanwhile
	case err != nil:
		return false, fmt.Errorf("autoinvestigate: start %s: %w", c.incident, err)
	case st.Replayed:
		return false, nil // another sweep started it first (same idempotency key)
	}
	if m.Log != nil {
		m.Log.Info("automatic investigation started", "incident", c.incident, "mode", m.Config.Mode)
	}
	return true, nil
}

// permitted checks the configured user's role in the organization (fail closed: no membership,
// no permission).
func (m *Monitor) permitted(ctx context.Context, org string) error {
	var role string
	err := m.Pool.QueryRow(ctx, `SELECT role FROM memberships WHERE organization_id = $1 AND user_id = $2`, org, m.Config.UserID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w (%s is not a member of %s)", ErrNotPermitted, m.Config.UserID, org)
	}
	if err != nil {
		return err
	}
	if !auth.Can(auth.Principal{Kind: auth.KindAdmin, UserID: m.Config.UserID, Role: auth.Role(role)}, auth.PermStartInvestigation) {
		return fmt.Errorf("%w (%s is %s in %s)", ErrNotPermitted, m.Config.UserID, role, org)
	}
	return nil
}

// admit runs inside the starter's insert transaction: one lock per organization, the quota count,
// and the audit row. Refusing rolls everything back.
func (m *Monitor) admit(ctx context.Context, tx pgx.Tx, c candidate, now time.Time) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tm_auto_investigate:' || $1))`, c.org); err != nil {
		return err
	}
	n, err := startedSince(ctx, tx, c.org, now.Add(-time.Hour))
	if err != nil {
		return err
	}
	if n >= m.Config.MaxPerHour {
		return errQuota
	}
	// The audit row carries the monitor's own clock, the one the quota is counted with.
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (id, project_id, actor_id, action, resource_type, resource_id, metadata, occurred_at)
		VALUES ($1, $2, $3, 'investigation.auto_start', 'incident', $4, jsonb_build_object('mode', $5::text, 'max_per_hour', $6::int), $7)`,
		storage.NewID("aud"), c.project, m.Config.UserID, c.incident, m.Config.Mode, m.Config.MaxPerHour, now)
	return err
}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// startedSince counts the organization's automatic starts since t (their audit rows).
func startedSince(ctx context.Context, db queryRower, org string, since time.Time) (int, error) {
	var n int
	err := db.QueryRow(ctx, `SELECT count(*) FROM audit_events a JOIN projects p ON p.id = a.project_id
		WHERE a.action = 'investigation.auto_start' AND p.organization_id = $1 AND a.occurred_at >= $2`, org, since).Scan(&n)
	return n, err
}

// Status is what the monitor reports for a project.
type Status struct {
	Enabled         bool
	Mode            string
	MaxPerHour      int
	LookbackHours   int
	StartedLastHour int
}

// Status reports the configuration and the organization's starts in the last hour.
func (m *Monitor) Status(ctx context.Context, projectID string) (Status, error) {
	var org string
	if err := m.Pool.QueryRow(ctx, `SELECT organization_id FROM projects WHERE id = $1`, projectID).Scan(&org); err != nil {
		return Status{}, fmt.Errorf("autoinvestigate: project: %w", err)
	}
	n, err := startedSince(ctx, m.Pool, org, m.now().Add(-time.Hour))
	if err != nil {
		return Status{}, err
	}
	return Status{Enabled: m.Config.Enabled, Mode: m.Config.Mode, MaxPerHour: m.Config.MaxPerHour,
		LookbackHours: int(m.Config.Lookback / time.Hour), StartedLastHour: n}, nil
}

// Run sweeps every interval until ctx ends. Errors are logged, never fatal.
func (m *Monitor) Run(ctx context.Context, every time.Duration) {
	if !m.Config.Enabled {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := m.Sweep(ctx); err != nil && ctx.Err() == nil && m.Log != nil {
			m.Log.Error("automatic investigation sweep", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
