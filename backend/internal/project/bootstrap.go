// Package project bootstraps the single v1 project, its admin user, tokens and registered
// services (design doc §32.12, roadmap I02).
package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/storage"
)

// Fixed IDs for the single v1 project and admin, so seed data and tests can refer to them.
const (
	ProjectID   = "prj_demo"
	ProjectName = "demo"
	AdminUserID = "usr_admin"
	GuestUserID = "usr_guest"
)

// Config is everything bootstrap needs.
type Config struct {
	RepoRoot    string // Time Machine repo root: contracts/ and demo/ are read from here
	AdminEmail  string
	AdminToken  string
	IngestToken string
	// GuestToken, if set, is the shared guest demo token (§32.13, DEC-063); empty creates none.
	GuestToken string
}

// Registration is a parsed, schema-valid demo/services/*.yaml file.
type Registration struct {
	Service    string `json:"service"`
	Repository struct {
		Name        string `json:"name"`
		LocalPath   string `json:"local_path"`
		CommitsFile string `json:"commits_file,omitempty"`
	} `json:"repository"`
	Runtime struct {
		Language      string `json:"language"`
		BuildProfile  string `json:"build_profile"`
		Port          int    `json:"port"`
		ReadinessPath string `json:"readiness_path"`
	} `json:"runtime"`
	Build struct {
		BuilderImage string            `json:"builder_image"`
		Flags        []string          `json:"flags"`
		MainPackage  string            `json:"main_package"`
		Env          map[string]string `json:"env"`
	} `json:"build"`
	Database struct {
		Engine          string   `json:"engine"`
		EngineVersion   string   `json:"engine_version"`
		MigrationsDir   string   `json:"migrations_dir"`
		Fixture         string   `json:"fixture"`
		InspectedTables []string `json:"inspected_tables"`
		AppEnvVar       string   `json:"app_env_var"`
		// IdleRecheckMS is how long the app's driver lets a pooled connection sit idle before it
		// checks it; 0 means undeclared, and the service then restarts per case (DEC-048).
		IdleRecheckMS int `json:"idle_recheck_ms,omitempty"`
	} `json:"database"`
	Routes        []Route           `json:"routes"`
	Dependencies  []Dependency      `json:"dependencies"`
	Env           map[string]string `json:"env"`
	EditablePaths []string          `json:"editable_paths"`
	AlwaysBlocked []string          `json:"always_blocked,omitempty"`
	Raw           map[string]any    `json:"-"`
	Hash          string            `json:"-"`
}

// Dependency is an external service the app calls; in a sandbox it is always a strict mock.
type Dependency struct {
	Name   string `json:"name"`
	EnvVar string `json:"env_var"`
	// Operations maps an operation name to "METHOD /path"; the strict mock trusts only these.
	Operations map[string]string `json:"operations"`
	// Fixture is the repo-relative strict-mock fixture linked into every manifest (DEC-034).
	Fixture string `json:"fixture,omitempty"`
}

// Route binds an operation to its business contract and pinned test sets.
type Route struct {
	Route          string `json:"route"`
	Contract       string `json:"contract"`
	ProtectedSuite string `json:"protected_suite"`
	Holdouts       string `json:"holdouts"`
	// Setup recreates the state the captured request needs (DEC-058); nil for most routes.
	Setup *RouteSetup `json:"setup,omitempty"`
}

// RouteSetup is a route's human-written setup (contracts/service.schema.json): steps that run
// before the captured request, and the path parameters of the captured request that take a value
// a step saved. Every manifest marks it SYNTHETIC.
type RouteSetup struct {
	Steps      []SetupStep       `json:"steps"`
	PathParams map[string]string `json:"path_params"`
}

// SetupStep is one setup request.
type SetupStep struct {
	StepID  string            `json:"step_id"`
	Request SetupRequest      `json:"request"`
	Save    map[string]string `json:"save,omitempty"`
}

// SetupRequest is a setup step's request; Body is any JSON value.
type SetupRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
}

// ErrMissingToken means a required token was not configured.
var ErrMissingToken = errors.New("project: TM_ADMIN_TOKEN and TM_INGEST_TOKEN must be set")

// LoadRegistrations reads and validates every demo/services/*.yaml under root.
func LoadRegistrations(root string) ([]Registration, error) {
	schema, err := compileSchema(filepath.Join(root, "contracts", "service.schema.json"))
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(root, "demo", "services", "*.yaml"))
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	sort.Strings(files)
	regs := make([]Registration, 0, len(files))
	for _, f := range files {
		reg, err := loadRegistration(f, schema)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
		regs = append(regs, reg)
	}
	return regs, nil
}

func compileSchema(path string) (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	doc, err := readJSON(path)
	if err != nil {
		return nil, err
	}
	if err := c.AddResource(path, doc); err != nil {
		return nil, fmt.Errorf("add schema: %w", err)
	}
	s, err := c.Compile(path)
	if err != nil {
		return nil, fmt.Errorf("compile schema: %w", err)
	}
	return s, nil
}

func readJSON(path string) (any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return doc, nil
}

func loadRegistration(path string, schema *jsonschema.Schema) (Registration, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Registration{}, err
	}
	var raw map[string]any
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return Registration{}, fmt.Errorf("yaml: %w", err)
	}
	// Round-trip through JSON so the schema validator sees JSON types.
	js, err := json.Marshal(raw)
	if err != nil {
		return Registration{}, fmt.Errorf("to json: %w", err)
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(string(js)))
	if err != nil {
		return Registration{}, err
	}
	if err := schema.Validate(doc); err != nil {
		return Registration{}, fmt.Errorf("invalid registration: %w", err)
	}
	var reg Registration
	if err := json.Unmarshal(js, &reg); err != nil {
		return Registration{}, err
	}
	reg.Raw = raw
	if reg.Hash, err = storage.CanonicalDigest(raw); err != nil {
		return Registration{}, err
	}
	return reg, nil
}

// Bootstrap idempotently creates the project, admin user, hashed tokens and registered services.
func Bootstrap(ctx context.Context, pool *pgxpool.Pool, cfg Config, regs []Registration) error {
	if cfg.AdminToken == "" || cfg.IngestToken == "" {
		return ErrMissingToken
	}
	if cfg.AdminEmail == "" {
		cfg.AdminEmail = "admin@timemachine.local"
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO projects (id, name) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`,
			ProjectID, ProjectName); err != nil {
			return fmt.Errorf("project: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, role) VALUES ($1, $2, 'Admin', 'admin')
			ON CONFLICT (id) DO UPDATE SET email = EXCLUDED.email`, AdminUserID, cfg.AdminEmail); err != nil {
			return fmt.Errorf("admin user: %w", err)
		}
		// The admin's role is its membership in the project's organization (P2-21). The PR grant
		// (§18.2) is not given here; it is an explicit, separate decision.
		if _, err := tx.Exec(ctx, `INSERT INTO memberships (organization_id, user_id, role)
			SELECT organization_id, $2, 'admin' FROM projects WHERE id = $1
			ON CONFLICT (organization_id, user_id) DO NOTHING`, ProjectID, AdminUserID); err != nil {
			return fmt.Errorf("admin membership: %w", err)
		}
		if err := ensureToken(ctx, tx, auth.KindAdmin, cfg.AdminToken, AdminUserID); err != nil {
			return err
		}
		if err := ensureToken(ctx, tx, auth.KindIngest, cfg.IngestToken, ""); err != nil {
			return err
		}
		if cfg.GuestToken != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, name, role) VALUES ($1, 'guest@timemachine.local', 'Guest', 'guest')
				ON CONFLICT (id) DO NOTHING`, GuestUserID); err != nil {
				return fmt.Errorf("guest user: %w", err)
			}
			if err := ensureToken(ctx, tx, auth.KindGuest, cfg.GuestToken, GuestUserID); err != nil {
				return err
			}
		}
		for _, reg := range regs {
			if err := upsertService(ctx, tx, reg); err != nil {
				return err
			}
		}
		return nil
	})
}

func ensureToken(ctx context.Context, tx pgx.Tx, kind, token, userID string) error {
	var user any
	if userID != "" {
		user = userID
	}
	_, err := tx.Exec(ctx, `INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (token_hash) DO NOTHING`,
		storage.NewID("tok"), ProjectID, user, kind, auth.HashToken(token))
	if err != nil {
		return fmt.Errorf("%s token: %w", kind, err)
	}
	return nil
}

// ServiceID is the stable ID for a registered service.
func ServiceID(name string) string { return "svc_" + name }

func upsertService(ctx context.Context, tx pgx.Tx, reg Registration) error {
	repoID := "rep_" + reg.Repository.Name
	if _, err := tx.Exec(ctx, `INSERT INTO repositories (id, project_id, provider, name, location)
		VALUES ($1, $2, 'local', $3, $4)
		ON CONFLICT (id) DO UPDATE SET location = EXCLUDED.location`,
		repoID, ProjectID, reg.Repository.Name, reg.Repository.LocalPath); err != nil {
		return fmt.Errorf("repository %s: %w", reg.Repository.Name, err)
	}
	raw, err := json.Marshal(reg.Raw)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE SET registration = EXCLUDED.registration,
			registration_hash = EXCLUDED.registration_hash, runtime = EXCLUDED.runtime`,
		ServiceID(reg.Service), ProjectID, repoID, reg.Service, reg.Runtime.Language, raw, reg.Hash); err != nil {
		return fmt.Errorf("service %s: %w", reg.Service, err)
	}
	return nil
}
