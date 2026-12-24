// Package preflight applies shared startup checks to interactive and scripted commands.
package preflight

import (
	"fmt"
	"sort"
	"strings"

	"terox/internal/cluster"
	"terox/internal/config"
)

// Options controls which configuration findings block startup.
type Options struct {
	// Strict promotes warnings unless explicitly allowed.
	Strict bool
	// AllowEmpty lets the interactive wizard create the first connection.
	AllowEmpty   bool
	AllowWarning map[string]bool
}

// Run collects configuration and shard expansion findings before applying policy.
func Run(cfg *config.Config) []config.Finding {
	fs := cfg.Findings()
	for _, svc := range cfg.ServiceNames() {
		for _, sto := range cfg.StorageNames(svc) {
			st := cfg.Services[svc].Storages[sto]
			if st == nil {
				// Findings already reports missing storage definitions.
				continue
			}
			if _, err := cluster.Expand(st); err != nil {
				id := svc + "/" + sto
				fs = append(fs, config.Finding{
					Code:     "storage-expand",
					Severity: config.SeverityError,
					Path:     id,
					Message:  fmt.Sprintf("%s: %v", id, err),
				})
			}
		}
	}
	return fs
}

// Partition separates errors, active warnings and acknowledged warnings.
func Partition(fs []config.Finding, allow map[string]bool) (errs, warns, overrides []config.Finding) {
	for _, f := range fs {
		switch {
		case f.IsError():
			errs = append(errs, f)
		case allow[f.Code]:
			overrides = append(overrides, f)
		default:
			warns = append(warns, f)
		}
	}
	return errs, warns, overrides
}

// Gate returns an error when the configured policy blocks startup.
func Gate(cfg *config.Config, fs []config.Finding, opt Options) error {
	errs, warns, _ := Partition(fs, opt.AllowWarning)
	bypass := opt.AllowEmpty && (cfg == nil || cfg.IsEmpty())
	if len(errs) > 0 && !bypass {
		return fmt.Errorf("refusing to start with %d config error(s) — fix them or run 'terox validate'", len(errs))
	}
	if opt.Strict && len(warns) > 0 && !bypass {
		return fmt.Errorf("refusing to start: %d config warning(s) under --strict", len(warns))
	}
	return nil
}

// UnknownAllowCodes identifies unrecognized entries in the warning allowlist.
func UnknownAllowCodes(allow map[string]bool) []string {
	known := AllCodes()
	var unknown []string
	for code := range allow {
		if !known[code] {
			unknown = append(unknown, code)
		}
	}
	sort.Strings(unknown)
	return unknown
}

// AllCodes lists the diagnostic codes understood by preflight.
func AllCodes() map[string]bool {
	codes := []string{
		"no-services", "target-name-invalid", "service-no-storages", "storage-empty", "host-template-empty",
		"port-invalid", "user-empty", "count-negative", "count-no-placeholder",
		"password-env-empty", "password-placeholder",
		"connect-timeout-negative",
		"ssl-rootcert-missing", "client-cert-pair", "profile-file-unreadable",
		"prod-insecure-tls", "prod-insecure-tls-allowed", "prod-require-unverified",
		"pg-duration-invalid", "pg-duration-subms", "query-timeout-low",
		"fanout-mode-invalid", "write-error-mode-invalid", "max-rows-negative",
		"fanout-concurrency-negative", "query-timeout-negative", "migration-timeout-negative",
		"write-mode-default-prod", "config-perms", "storage-expand",
	}
	m := make(map[string]bool, len(codes))
	for _, c := range codes {
		m[c] = true
	}
	return m
}

// ParseAllowWarning collects warning codes from repeated --allow-warning flags.
func ParseAllowWarning(values []string) map[string]bool {
	allow := map[string]bool{}
	for _, v := range values {
		for code := range strings.SplitSeq(v, ",") {
			if c := strings.TrimSpace(code); c != "" {
				allow[c] = true
			}
		}
	}
	return allow
}
