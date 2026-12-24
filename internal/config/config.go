// Package config resolves, validates and persists Terox connection settings.
package config

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"terox/internal/filelock"
	"terox/internal/strictyaml"
)

// Config holds application defaults and the service hierarchy stored in YAML.
type Config struct {
	WriteModeDefault bool `yaml:"write_mode_default"`
	// Editor selects the interactive input backend: tea or readline.
	Editor string `yaml:"editor,omitempty"`
	// AutoKeymap converts input typed with the Cyrillic layout outside quoted SQL.
	AutoKeymap *bool `yaml:"auto_keymap,omitempty"`
	Timing     *bool `yaml:"timing,omitempty"`
	Impact     *bool `yaml:"impact,omitempty"`
	Suggest    *bool `yaml:"suggest,omitempty"`
	Expanded   *bool `yaml:"expanded,omitempty"`
	// MaxRows distinguishes an explicit zero (unlimited) from an omitted limit.
	MaxRows    *int   `yaml:"max_rows"`
	FanoutMode string `yaml:"fanout_mode,omitempty"`
	// FanoutConcurrency caps the number of shards queried in parallel.
	FanoutConcurrency int `yaml:"fanout_concurrency,omitempty"`
	// QueryTimeout applies separately to each shard.
	QueryTimeout Duration `yaml:"query_timeout"`

	StatementTimeout string `yaml:"statement_timeout,omitempty"`
	LockTimeout      string `yaml:"lock_timeout,omitempty"`
	// MigrationTimeout is a client deadline. Zero leaves enforcement to the server.
	MigrationTimeout Duration `yaml:"migration_timeout,omitempty"`

	// WriteErrorMode controls whether a failure cancels writes to other shards.
	WriteErrorMode string `yaml:"write_error_mode,omitempty"`

	// AllowInsecureProd permits unencrypted connections to remote production hosts.
	AllowInsecureProd bool `yaml:"allow_insecure_prod,omitempty"`

	Services map[string]*Service `yaml:"services"`

	path        string `yaml:"-"`
	diskVersion [sha256.Size]byte
}

// Service groups related clusters under one configuration name.
type Service struct {
	Storages map[string]*Storage `yaml:"storages"`
}

// Storage defines a cluster or a single database with Count set to one.
type Storage struct {
	HostTemplate string `yaml:"host_template"`
	DBTemplate   string `yaml:"db_template"`
	Port         int    `yaml:"port"`
	User         string `yaml:"user"`
	Password     string `yaml:"password"`
	Count        int    `yaml:"count"`
	// MigrationRole selects the role for writes. Leave it empty to retain the connection role.
	MigrationRole  string   `yaml:"migration_role,omitempty"`
	SSLMode        string   `yaml:"sslmode,omitempty"`
	SSLRootCert    string   `yaml:"sslrootcert,omitempty"`
	SSLCert        string   `yaml:"sslcert,omitempty"`
	SSLKey         string   `yaml:"sslkey,omitempty"`
	ConnectTimeout Duration `yaml:"connect_timeout,omitempty"`
	// PasswordEnv names the environment variable that overrides Password.
	PasswordEnv string `yaml:"password_env,omitempty"`
	// PassFile points to a libpq password file for connections without an explicit password.
	PassFile string `yaml:"passfile,omitempty"`
	// Prod enables production warnings and stricter preflight checks.
	Prod bool `yaml:"prod"`
}

// Duration accepts Go duration strings in YAML.
type Duration time.Duration

func (d Duration) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	if s == "" {
		*d = 0
		return nil
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

// Defaults fills unset fields without overriding explicit choices.
func (c *Config) Defaults() {
	if c.MaxRows == nil {
		v := 1000
		c.MaxRows = &v
	}
	c.FanoutMode = strings.ToLower(strings.TrimSpace(c.FanoutMode))
	if c.FanoutMode == "" {
		c.FanoutMode = "parallel"
	}
	if c.QueryTimeout == 0 {
		c.QueryTimeout = Duration(30 * time.Second)
	}
	if c.StatementTimeout == "" {
		c.StatementTimeout = "5s"
	}
	if c.Services == nil {
		c.Services = map[string]*Service{}
	}
}

// Path returns the file used by Save.
func (c *Config) Path() string { return c.path }

// AutoKeymapEnabled reports whether to correct the keyboard layout on startup.
func (c *Config) AutoKeymapEnabled() bool { return c.AutoKeymap == nil || *c.AutoKeymap }

// TimingEnabled reports whether to show query durations on startup.
func (c *Config) TimingEnabled() bool { return c.Timing == nil || *c.Timing }

// ImpactEnabled reports whether to preview affected rows before writes.
func (c *Config) ImpactEnabled() bool { return c.Impact != nil && *c.Impact }

// SuggestEnabled reports whether inline suggestions start enabled.
func (c *Config) SuggestEnabled() bool { return c.Suggest == nil || *c.Suggest }

// ExpandedDefault reports whether results start in vertical format.
func (c *Config) ExpandedDefault() bool { return c.Expanded != nil && *c.Expanded }

// ProbeConcurrency respects the fanout cap but ignores
// sequential mode so health checks do not stall the UI.
func (c *Config) ProbeConcurrency(n int) int {
	if n < 1 {
		return 1
	}
	if c.FanoutConcurrency > 0 && c.FanoutConcurrency < n {
		return c.FanoutConcurrency
	}
	return n
}

// Concurrency returns the worker limit for n shards, never less than one.
func (c *Config) Concurrency(n int) int {
	if strings.EqualFold(strings.TrimSpace(c.FanoutMode), "sequential") {
		return 1
	}
	if c.FanoutConcurrency > 0 && c.FanoutConcurrency < n {
		return c.FanoutConcurrency
	}
	if n < 1 {
		return 1
	}
	return n
}

// StopWritesOnError reports whether the first failed write cancels outstanding work.
func (c *Config) StopWritesOnError() bool {
	return !strings.EqualFold(strings.TrimSpace(c.WriteErrorMode), "continue")
}

// MaxRowsValue defaults to 1000 rows. An explicit zero disables the limit.
func (c *Config) MaxRowsValue() int {
	if c.MaxRows == nil {
		return 1000
	}
	return *c.MaxRows
}

// ServiceNames returns service names in sorted order.
func (c *Config) ServiceNames() []string {
	names := make([]string, 0, len(c.Services))
	for name := range c.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// StorageNames returns sorted storage names for a service.
func (c *Config) StorageNames(service string) []string {
	svc, ok := c.Services[service]
	if !ok || svc == nil {
		return nil
	}
	names := make([]string, 0, len(svc.Storages))
	for name := range svc.Storages {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// DefaultPath locates the user configuration under XDG_CONFIG_HOME or ~/.config.
func DefaultPath() (string, error) {
	if env := os.Getenv("TEROX_CONFIG"); env != "" {
		return env, nil
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "terox", "config.yaml"), nil
}

// ResolvePath checks the explicit path, TEROX_CONFIG, working directory, executable directory
// and user configuration, in that order.
func ResolvePath(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if env := os.Getenv("TEROX_CONFIG"); env != "" {
		return env, nil
	}
	if _, err := os.Stat("config.yaml"); err == nil {
		if abs, err := filepath.Abs("config.yaml"); err == nil {
			return abs, nil
		}
		return "config.yaml", nil
	}
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "config.yaml")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return DefaultPath()
}

var validatePlaceholderRe = regexp.MustCompile(`\{p1?(?::\d+)?\}`)

var pgDurationRe = regexp.MustCompile(`^(0|[0-9]+(\.[0-9]+)?\s?(us|ms|s|min|h|d)?)$`)

// ValidatePGDuration checks a timeout before it is interpolated into a PostgreSQL SET statement.
func ValidatePGDuration(name, val string) (errMsg, warnMsg string) {
	val = strings.TrimSpace(val)
	if val == "" {
		return "", ""
	}
	// PostgreSQL interprets leading zeros as octal for integer GUC values.
	if !pgDurationRe.MatchString(val) || (len(val) > 1 && val[0] == '0' && val[1] >= '0' && val[1] <= '9') {
		return name + ": " + val + " is not a valid PostgreSQL duration (e.g. 500ms, 5s, 2min)", ""
	}
	// PostgreSQL rounds fractional units to the next smaller supported unit
	// before converting to the integer millisecond GUC. 0.001min is 0s, not 60ms.
	ms, ok := pgDurationMillis(val)
	if !ok || ms > math.MaxInt32 {
		return name + ": " + val + " exceeds PostgreSQL timeout range (maximum 2147483647ms)", ""
	}
	if ms == 0 && strings.ContainsAny(val, "123456789") {
		msg := name + ": '" + val + "' is rounded to 0 by PostgreSQL (timeout disabled)"
		if strings.HasSuffix(val, "min") || strings.HasSuffix(val, "h") || strings.HasSuffix(val, "d") {
			return msg + "; use explicit milliseconds or 0", ""
		}
		return "", msg
	}
	return "", ""
}

func pgDurationMillis(val string) (float64, bool) {
	v := strings.ToLower(strings.TrimSpace(val))
	mult := 1.0 // PostgreSQL interprets bare numbers as milliseconds.
	for _, u := range []struct {
		suf  string
		mult float64
	}{{"us", 0.001}, {"ms", 1}, {"min", 60000}, {"s", 1000}, {"h", 3600000}, {"d", 86400000}} {
		if strings.HasSuffix(v, u.suf) {
			mult = u.mult
			v = strings.TrimSpace(strings.TrimSuffix(v, u.suf))
			break
		}
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false
	}
	ms := f * mult
	switch mult {
	case 86400000:
		ms = math.RoundToEven(f*24) * 3600000
	case 3600000:
		ms = math.RoundToEven(f*60) * 60000
	case 60000:
		ms = math.RoundToEven(f*60) * 1000
	case 1:
		if strings.HasSuffix(val, "ms") {
			ms = math.RoundToEven(f*1000) / 1000
		}
	}
	return math.RoundToEven(ms), true
}

var validSSLModes = map[string]bool{
	"disable": true, "allow": true, "prefer": true, "require": true, "verify-ca": true, "verify-full": true,
}

var insecureSSLModes = map[string]bool{
	"": true, "disable": true, "allow": true, "prefer": true,
}

// EffectiveSSLMode uses the same default as the connection layer: an empty mode means disable.
func (s *Storage) EffectiveSSLMode() string {
	m := strings.ToLower(strings.TrimSpace(s.SSLMode))
	if m == "" {
		return "disable"
	}
	return m
}

// ExpandUserPath expands a leading tilde for the current user.
func ExpandUserPath(p string) string {
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return p
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	}
	return p
}

func isLoopbackHostTemplate(template string) bool {
	h := strings.ToLower(strings.TrimSpace(template))
	if h == "localhost" {
		return true
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// Validate separates blocking configuration errors from warnings.
func (c *Config) Validate() (errs, warns []string) {
	return splitFindings(c.Findings())
}

// Findings returns structured diagnostics with stable codes for automated checks.
func (c *Config) Findings() []Finding {
	var fs []Finding
	addErr := func(code, path, msg string) {
		fs = append(fs, Finding{Code: code, Severity: SeverityError, Path: path, Message: msg})
	}
	addWarn := func(code, path, msg string) {
		fs = append(fs, Finding{Code: code, Severity: SeverityWarning, Path: path, Message: msg})
	}

	if len(c.Services) == 0 {
		addErr("no-services", "", "no services defined")
	}
	checkName := func(kind, name string) {
		if name == "" || name != strings.TrimSpace(name) || strings.Contains(name, "/") {
			addErr("target-name-invalid", name, fmt.Sprintf("invalid %s name %q: expected a non-empty name without '/' or surrounding whitespace", kind, name))
		}
	}
	for _, sName := range c.ServiceNames() {
		checkName("service", sName)
		svc := c.Services[sName]
		if svc == nil || len(svc.Storages) == 0 {
			addWarn("service-no-storages", sName, fmt.Sprintf("service %q has no storages", sName))
			continue
		}
		for _, stName := range c.StorageNames(sName) {
			checkName("storage", stName)
			st := svc.Storages[stName]
			id := sName + "/" + stName
			if st == nil {
				// A YAML key without a value decodes to a nil storage.
				addErr("storage-empty", id, id+": empty storage definition (expected host_template/user/...)")
				continue
			}
			if strings.TrimSpace(st.HostTemplate) == "" {
				addErr("host-template-empty", id, id+": empty host_template")
			}
			if st.Port <= 0 || st.Port > 65535 {
				addErr("port-invalid", id, fmt.Sprintf("%s: invalid port %d", id, st.Port))
			}
			if strings.TrimSpace(st.User) == "" {
				addWarn("user-empty", id, id+": empty user")
			}
			if st.Count < 0 {
				addErr("count-negative", id, fmt.Sprintf("%s: count must be >= 0, got %d", id, st.Count))
			}
			count := st.Count
			if count <= 0 {
				count = 1
			}
			hostPH := validatePlaceholderRe.MatchString(st.HostTemplate)
			dbPH := validatePlaceholderRe.MatchString(st.DBTemplate)
			if count > 1 && !hostPH && !dbPH {
				addWarn("count-no-placeholder", id, fmt.Sprintf("%s: count=%d but no {p}/{p1} placeholder — every shard resolves to the same host/db", id, count))
			}
			switch {
			case st.PasswordEnv != "":
				if os.Getenv(st.PasswordEnv) == "" {
					addWarn("password-env-empty", id, fmt.Sprintf("%s: password_env=%s but that environment variable is empty/unset — the connection password will be EMPTY", id, st.PasswordEnv))
				}
			case st.Password == "changeme" || (st.Password == "" && strings.TrimSpace(st.PassFile) == ""):
				// A placeholder password can mask credentials from the passfile.
				addWarn("password-placeholder", id, id+": placeholder/empty password")
			}
			if st.ConnectTimeout < 0 {
				addErr("connect-timeout-negative", id, id+": connect_timeout must not be negative")
			}
			if m := st.EffectiveSSLMode(); (m == "verify-ca" || m == "verify-full") && strings.TrimSpace(st.SSLRootCert) == "" {
				addWarn("ssl-rootcert-missing", id, fmt.Sprintf("%s: sslmode=%s without sslrootcert — relies on the system CA store; set sslrootcert for a managed CA workflow", id, m))
			}
			if (strings.TrimSpace(st.SSLCert) == "") != (strings.TrimSpace(st.SSLKey) == "") {
				addErr("client-cert-pair", id, id+": sslcert and sslkey must be set together for client-certificate (mTLS) auth")
			}
			for _, f := range []struct{ name, path string }{
				{"sslrootcert", st.SSLRootCert},
				{"sslcert", st.SSLCert},
				{"sslkey", st.SSLKey},
				{"passfile", st.PassFile},
			} {
				p := strings.TrimSpace(f.path)
				if p == "" {
					continue
				}
				// libpq treats "system" as a trust store selector, not a file name.
				if f.name == "sslrootcert" && strings.EqualFold(p, "system") {
					continue
				}
				resolved := ExpandUserPath(p)
				if strings.HasPrefix(resolved, "~") {
					continue
				}
				if _, err := os.Stat(resolved); err != nil {
					addWarn("profile-file-unreadable", id, fmt.Sprintf("%s: %s %q is not readable (%v) — the connection will fail until it exists on the target host", id, f.name, p, err))
				}
			}
			if mode := st.EffectiveSSLMode(); !validSSLModes[mode] {
				addErr("invalid-sslmode", id, fmt.Sprintf("%s: unknown sslmode %q (expected disable|allow|prefer|require|verify-ca|verify-full)", id, st.SSLMode))
			}
			if st.Prod {
				mode := st.EffectiveSSLMode()
				switch {
				case insecureSSLModes[mode]:
					switch {
					case isLoopbackHostTemplate(st.HostTemplate):
					case c.AllowInsecureProd:
						addWarn("prod-insecure-tls-allowed", id, fmt.Sprintf(
							"%s: PROD cluster uses sslmode=%s — password and data travel unencrypted (allowed by allow_insecure_prod)",
							id, mode))
					default:
						addErr("prod-insecure-tls", id, fmt.Sprintf(
							"%s: PROD cluster uses sslmode=%s — password and data travel unencrypted; set sslmode: verify-full (or require), or set allow_insecure_prod: true to override",
							id, mode))
					}
				case mode == "require":
					// Encryption alone does not authenticate the server.
					addWarn("prod-require-unverified", id, fmt.Sprintf(
						"%s: PROD cluster uses sslmode=require — traffic is encrypted but the server certificate is NOT verified (MITM possible); use verify-full with a CA for an authenticated connection",
						id))
				}
			}
		}
	}
	for _, d := range []struct{ name, val string }{
		{"statement_timeout", c.StatementTimeout}, {"lock_timeout", c.LockTimeout},
	} {
		if e, w := ValidatePGDuration(d.name, d.val); e != "" {
			addErr("pg-duration-invalid", "", e)
		} else if w != "" {
			addWarn("pg-duration-subms", "", w)
		}
	}
	if d := time.Duration(c.QueryTimeout); d > 0 && d < time.Second {
		addWarn("query-timeout-low", "", fmt.Sprintf("query_timeout is very low (%s) — many real queries will time out", d))
	}
	if m := strings.ToLower(strings.TrimSpace(c.FanoutMode)); m != "" && m != "parallel" && m != "sequential" {
		addErr("fanout-mode-invalid", "", fmt.Sprintf("fanout_mode must be 'parallel' or 'sequential', got %q", c.FanoutMode))
	}
	if m := strings.ToLower(strings.TrimSpace(c.WriteErrorMode)); m != "" && m != "stop" && m != "continue" {
		addErr("write-error-mode-invalid", "", fmt.Sprintf("write_error_mode must be 'stop' or 'continue', got %q", c.WriteErrorMode))
	}
	if c.MaxRows != nil && *c.MaxRows < 0 {
		addErr("max-rows-negative", "", fmt.Sprintf("max_rows must be >= 0 (0 = unlimited), got %d", *c.MaxRows))
	}
	if c.FanoutConcurrency < 0 {
		addErr("fanout-concurrency-negative", "", fmt.Sprintf("fanout_concurrency must be >= 0, got %d", c.FanoutConcurrency))
	}
	if c.QueryTimeout < 0 {
		addErr("query-timeout-negative", "", "query_timeout must not be negative")
	}
	if c.MigrationTimeout < 0 {
		addErr("migration-timeout-negative", "", "migration_timeout must not be negative")
	}
	if c.WriteModeDefault {
		for _, sName := range c.ServiceNames() {
			svc := c.Services[sName]
			if svc == nil {
				continue
			}
			for _, stName := range c.StorageNames(sName) {
				if st := svc.Storages[stName]; st != nil && st.Prod {
					addWarn("write-mode-default-prod", sName+"/"+stName, "write_mode_default: true starts in write mode and there is at least one prod cluster ("+sName+"/"+stName+") — consider starting read-only and enabling writes with \\write on")
					break
				}
			}
		}
	}
	// Configuration files may contain plaintext passwords.
	if c.path != "" {
		if info, err := os.Stat(c.path); err == nil {
			if perm := info.Mode().Perm(); perm&0o077 != 0 {
				addWarn("config-perms", "", fmt.Sprintf(
					"config file %s is mode %#o — it may contain plaintext passwords; tighten it to 0600 (chmod 600 %s)",
					c.path, perm, c.path))
			}
		}
	}
	return fs
}

// Load returns a configuration bound to path. On first use it returns defaults and an error
// wrapping os.ErrNotExist so the wizard can create the file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			c := &Config{path: path}
			c.Defaults()
			return c, err
		}
		return nil, err
	}
	var c Config
	// Reject misspelled keys rather than silently falling back to defaults.
	if err := strictyaml.Decode(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	c.path = path
	c.diskVersion = sha256.Sum256(data)
	c.Defaults()
	return &c, nil
}

// Save atomically replaces the configuration file with mode 0600.
func (c *Config) Save() error {
	if c.path == "" {
		return fmt.Errorf("config has no path set")
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return err
	}
	_ = enc.Close()
	data := buf.Bytes()
	// Preserve user comments when the wizard rewrites the file.
	unlock, err := filelock.Acquire(c.path+".lock", true)
	if err != nil {
		return err
	}
	defer unlock()
	old, err := os.ReadFile(c.path)
	var version [sha256.Size]byte
	if err == nil {
		version = sha256.Sum256(old)
	} else if !os.IsNotExist(err) {
		return err
	}
	if version != c.diskVersion {
		return fmt.Errorf("config changed on disk; reload before saving %s", c.path)
	}
	if err == nil {
		if merged, err := mergeYAMLComments(old, data); err == nil {
			data = merged
		}
	}
	// Create the temporary file in the same directory so rename stays on one filesystem.
	dir := filepath.Dir(c.path)
	f, err := os.CreateTemp(dir, ".terox-config-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, c.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	c.diskVersion = sha256.Sum256(data)
	return nil
}

// Match YAML keys rather than line numbers so comments
// follow their settings when fields move.
func mergeYAMLComments(oldBytes, newBytes []byte) ([]byte, error) {
	var oldDoc, newDoc yaml.Node
	if err := yaml.Unmarshal(oldBytes, &oldDoc); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(newBytes, &newDoc); err != nil {
		return nil, err
	}
	if len(oldDoc.Content) == 0 || len(newDoc.Content) == 0 {
		return nil, fmt.Errorf("empty document")
	}
	copyYAMLComments(oldDoc.Content[0], newDoc.Content[0])
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&newDoc); err != nil {
		return nil, err
	}
	_ = enc.Close()
	return buf.Bytes(), nil
}

func copyYAMLComments(old, new *yaml.Node) {
	if old == nil || new == nil || old.Kind != new.Kind {
		return
	}
	new.HeadComment = orStr(new.HeadComment, old.HeadComment)
	new.LineComment = orStr(new.LineComment, old.LineComment)
	new.FootComment = orStr(new.FootComment, old.FootComment)
	if new.Kind != yaml.MappingNode {
		return
	}
	oldKeyNode := map[string]*yaml.Node{}
	oldValNode := map[string]*yaml.Node{}
	for i := 0; i+1 < len(old.Content); i += 2 {
		oldKeyNode[old.Content[i].Value] = old.Content[i]
		oldValNode[old.Content[i].Value] = old.Content[i+1]
	}
	for i := 0; i+1 < len(new.Content); i += 2 {
		k := new.Content[i].Value
		if okn, ok := oldKeyNode[k]; ok {
			new.Content[i].HeadComment = orStr(new.Content[i].HeadComment, okn.HeadComment)
			new.Content[i].LineComment = orStr(new.Content[i].LineComment, okn.LineComment)
			new.Content[i].FootComment = orStr(new.Content[i].FootComment, okn.FootComment)
			copyYAMLComments(oldValNode[k], new.Content[i+1])
		}
	}
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// IsEmpty reports whether all services lack configured storage.
func (c *Config) IsEmpty() bool {
	for _, svc := range c.Services {
		if svc != nil && len(svc.Storages) > 0 {
			return false
		}
	}
	return true
}
