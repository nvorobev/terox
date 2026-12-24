// Package wizard registers PostgreSQL connections interactively.
package wizard

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/charmbracelet/huh"

	"terox/internal/cluster"
	"terox/internal/config"
)

// Run adds a connection to cfg, saves it and returns its service and storage names.
func Run(cfg *config.Config) (service, storage string, err error) {
	return run(cfg, (*huh.Form).Run)
}
func run(cfg *config.Config, runForm func(*huh.Form) error) (service, storage string, err error) {
	var (
		firstHost string
		lastHost  string
		portStr   = "5432"
		dbName    = "master"
		user      string
		password  string
		isProd    bool
		sslMode   = "require"
		writeRole string
	)

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().Title("Service name").Placeholder("shop").Value(&service).
				Validate(nonEmpty("service")),
			huh.NewInput().Title("Storage name").Placeholder("sharded").Value(&storage).
				Validate(nonEmpty("storage")),
		),
		huh.NewGroup(
			huh.NewInput().Title("First host").
				Placeholder("db-shop-node001.example.org").Value(&firstHost).
				Validate(nonEmpty("first host")),
			huh.NewInput().Title("Last host (same as first for a single DB)").
				Placeholder("db-shop-node128.example.org").Value(&lastHost),
		),
		huh.NewGroup(
			huh.NewInput().Title("Port").Value(&portStr).Validate(validPort),
			huh.NewInput().Title("Database (use {p}/{p1} for per-shard names)").
				Placeholder("master  or  shard_{p}").Value(&dbName),
			huh.NewInput().Title("User").Value(&user).Validate(nonEmpty("user")),
			huh.NewInput().Title("Password").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewConfirm().Title("Production cluster?").
				Description("Marks the cluster prod: red prompt badge + barriers for unprotected operations.").
				Value(&isProd),
			huh.NewInput().Title("Write role (optional)").
				Description("Writes elevate via 'set local role <role>' (a full-write, non-superuser role). Leave blank for none.").
				Value(&writeRole),
			huh.NewSelect[string]().Title("TLS (sslmode)").
				Description("verify-full: encrypted + server identity verified (recommended for prod).\nrequire: encrypted only (MITM possible). disable: no TLS — local only.").
				Options(
					huh.NewOption("verify-full — recommended for prod", "verify-full"),
					huh.NewOption("require — encrypted, certificate NOT verified", "require"),
					huh.NewOption("disable — no TLS (local/dev only)", "disable"),
				).Value(&sslMode),
		),
	)
	if err := runForm(form); err != nil {
		return "", "", err
	}

	if strings.TrimSpace(lastHost) == "" {
		lastHost = firstHost
	}
	derived, err := cluster.DeriveHostTemplate(strings.TrimSpace(firstHost), strings.TrimSpace(lastHost))
	if err != nil {
		return "", "", err
	}
	port, _ := strconv.Atoi(strings.TrimSpace(portStr))

	st := &config.Storage{
		HostTemplate:  derived.HostTemplate,
		DBTemplate:    strings.TrimSpace(dbName),
		Port:          port,
		User:          strings.TrimSpace(user),
		Password:      password,
		Count:         derived.Count,
		Prod:          isProd,
		SSLMode:       sslMode,
		MigrationRole: strings.TrimSpace(writeRole),
	}

	if err := confirmPreview(st, derived, runForm); err != nil {
		return "", "", err
	}

	if err := saveStorage(cfg, service, storage, st); err != nil {
		return "", "", err
	}
	return service, storage, nil
}

func saveStorage(cfg *config.Config, service, storage string, st *config.Storage) error {
	next := *cfg
	next.Services = maps.Clone(cfg.Services)
	if next.Services == nil {
		next.Services = map[string]*config.Service{}
	}
	var svc config.Service
	if prev := cfg.Services[service]; prev != nil {
		if _, ok := prev.Storages[storage]; ok {
			return fmt.Errorf("storage %s/%s already exists", service, storage)
		}
		svc = *prev
		svc.Storages = maps.Clone(prev.Storages)
	}
	if svc.Storages == nil {
		svc.Storages = map[string]*config.Storage{}
	}
	svc.Storages[storage] = st
	next.Services[service] = &svc
	if errs, _ := next.Validate(); len(errs) > 0 {
		return fmt.Errorf("invalid config: %s", strings.Join(errs, "; "))
	}
	if err := next.Save(); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	*cfg = next
	return nil
}

func confirmPreview(st *config.Storage, d cluster.DerivedTemplate, runForm func(*huh.Form) error) error {
	shards, err := cluster.Expand(st)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Template: %s\n", st.HostTemplate)
	fmt.Fprintf(&b, "Shards:   %d\n\n", len(shards))
	preview := func(s cluster.Shard) {
		fmt.Fprintf(&b, "  %-8s %s:%d/%s\n", s.Label, s.Host, s.Port, s.DB)
	}
	switch {
	case len(shards) <= 4:
		for _, s := range shards {
			preview(s)
		}
	default:
		preview(shards[0])
		preview(shards[1])
		b.WriteString("  ...\n")
		preview(shards[len(shards)-2])
		preview(shards[len(shards)-1])
	}
	// The one-based template cannot represent a range starting at an arbitrary number.
	if d.Start != 1 {
		return fmt.Errorf("hosts start at %d, but the wizard's template numbers from 1 — registering this would generate the wrong hosts (starting at 1, not %d).\nedit config.yaml manually for a non-1-based range, or use hosts that start at 1", d.Start, d.Start)
	}

	confirmed := false
	err = runForm(huh.NewForm(huh.NewGroup(
		huh.NewConfirm().Title("Register this cluster?").Description(b.String()).Value(&confirmed),
	)))
	if err != nil {
		return err
	}
	if !confirmed {
		return fmt.Errorf("cancelled")
	}
	return nil
}

func nonEmpty(field string) func(string) error {
	return func(s string) error {
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("%s is required", field)
		}
		return nil
	}
}

func validPort(s string) error {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 || n > 65535 {
		return fmt.Errorf("invalid port")
	}
	return nil
}
