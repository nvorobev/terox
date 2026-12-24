// Package cluster expands connection templates and resolves shard selections.
package cluster

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"terox/internal/config"
)

// Shard holds the connection settings for one position in a storage.
type Shard struct {
	// Position is zero-based within the storage.
	Position int
	// Label identifies this shard in selectors and query results.
	Label    string
	Host     string
	DB       string
	Port     int
	User     string
	Password string
	SSLMode  string
	// Omit unset profile fields from the DSN.
	SSLRootCert    string
	SSLCert        string
	SSLKey         string
	ConnectTimeout time.Duration
	// PassFile lets libpq read credentials without embedding them in the DSN.
	PassFile string
}

// LabelDB includes the database name only when it differs from the label.
func (s Shard) LabelDB() string {
	if s.DB != "" && !strings.EqualFold(s.Label, s.DB) {
		return s.Label + "/" + s.DB
	}
	return s.Label
}

var placeholderRe = regexp.MustCompile(`\{(p1?)(?::(\d+))?\}`)

// Positions start at zero; {p1} shifts the value before padding.
func resolveTemplate(tmpl string, p int) string {
	return placeholderRe.ReplaceAllStringFunc(tmpl, func(m string) string {
		groups := placeholderRe.FindStringSubmatch(m)
		base := groups[1]
		width := groups[2]

		val := p
		if base == "p1" {
			val = p + 1
		}
		s := strconv.Itoa(val)
		if width != "" {
			w, _ := strconv.Atoi(width)
			if len(s) < w {
				s = strings.Repeat("0", w-len(s)) + s
			}
		}
		return s
	})
}

func hostLabel(host string, p int) string {
	head := host
	if i := strings.IndexByte(head, '.'); i >= 0 {
		head = head[:i]
	}
	if i := strings.LastIndexByte(head, '-'); i >= 0 {
		return head[i+1:]
	}
	if head != "" {
		return head
	}
	return fmt.Sprintf("p%d", p)
}

// Expand resolves one connection per shard and rejects duplicate destinations.
func Expand(st *config.Storage) ([]Shard, error) {
	if st.HostTemplate == "" {
		return nil, fmt.Errorf("storage has empty host_template")
	}
	count := st.Count
	if count <= 0 {
		count = 1
	}
	sslmode := st.EffectiveSSLMode()
	// An explicit password environment variable takes precedence over the YAML password.
	password := st.Password
	if st.PasswordEnv != "" {
		password = os.Getenv(st.PasswordEnv)
	}
	// libpq accepts whole seconds. Rounding down could disable the timeout.
	connectTimeout := time.Duration(st.ConnectTimeout)
	if connectTimeout > 0 && connectTimeout < time.Second {
		connectTimeout = time.Second
	} else if connectTimeout > 0 {
		connectTimeout = connectTimeout.Truncate(time.Second)
	}
	db := st.DBTemplate
	if db == "" {
		db = "master"
	}
	// Derive the label from the component that varies across shards.
	hostSharded := placeholderRe.MatchString(st.HostTemplate)
	dbSharded := placeholderRe.MatchString(db)
	shards := make([]Shard, 0, count)
	seen := make(map[string]bool, count)
	labelCount := make(map[string]int, count)
	for p := 0; p < count; p++ {
		host := resolveTemplate(st.HostTemplate, p)
		resolvedDB := resolveTemplate(db, p)
		// Duplicate endpoints would execute the same write more than once.
		key := host + "\x00" + strconv.Itoa(st.Port) + "\x00" + resolvedDB
		if seen[key] {
			return nil, fmt.Errorf("count=%d produces duplicate target %s:%d/%s — add a {p}/{p1} placeholder to host_template or db_template so each shard is distinct", count, host, st.Port, resolvedDB)
		}
		seen[key] = true
		label := hostLabel(host, p)
		if !hostSharded && dbSharded {
			label = resolvedDB
		}
		labelCount[label]++
		shards = append(shards, Shard{
			Position:       p,
			Label:          label,
			Host:           host,
			DB:             resolvedDB,
			Port:           st.Port,
			User:           st.User,
			Password:       password,
			SSLMode:        sslmode,
			SSLRootCert:    config.ExpandUserPath(strings.TrimSpace(st.SSLRootCert)),
			SSLCert:        config.ExpandUserPath(strings.TrimSpace(st.SSLCert)),
			SSLKey:         config.ExpandUserPath(strings.TrimSpace(st.SSLKey)),
			ConnectTimeout: connectTimeout,
			PassFile:       config.ExpandUserPath(strings.TrimSpace(st.PassFile)),
		})
	}
	disambiguateLabels(shards, labelCount)
	return shards, nil
}

// Only suffix colliding labels with their position so existing selectors stay stable.
func disambiguateLabels(shards []Shard, labelCount map[string]int) {
	for i := range shards {
		if labelCount[shards[i].Label] > 1 {
			shards[i].Label = fmt.Sprintf("%s#%d", shards[i].Label, shards[i].Position)
		}
	}
}

var numRe = regexp.MustCompile(`\d+`)

// DerivedTemplate describes the numeric range inferred from two host names.
type DerivedTemplate struct {
	HostTemplate string
	Start        int // First observed host number.
	Count        int
	Width        int // Zero means no padding.
}

// DeriveHostTemplate infers a template from hosts differing in a single numeric component.
func DeriveHostTemplate(first, last string) (DerivedTemplate, error) {
	if first == last {
		return DerivedTemplate{HostTemplate: first, Start: 1, Count: 1, Width: 0}, nil
	}
	firstNums := numRe.FindAllStringIndex(first, -1)
	lastNums := numRe.FindAllStringIndex(last, -1)
	if len(firstNums) == 0 {
		return DerivedTemplate{}, fmt.Errorf("first host %q has no numeric segment", first)
	}
	if len(firstNums) != len(lastNums) {
		return DerivedTemplate{}, fmt.Errorf("hosts %q and %q have different shapes", first, last)
	}

	diffIdx := -1
	for i := range firstNums {
		fSeg := first[firstNums[i][0]:firstNums[i][1]]
		lSeg := last[lastNums[i][0]:lastNums[i][1]]
		if first[:firstNums[i][0]] != last[:lastNums[i][0]] {
			continue
		}
		if fSeg != lSeg {
			if diffIdx != -1 {
				return DerivedTemplate{}, fmt.Errorf("hosts differ in more than one numeric segment")
			}
			diffIdx = i
		}
	}
	if diffIdx == -1 {
		return DerivedTemplate{}, fmt.Errorf("hosts %q and %q differ only in a non-numeric segment", first, last)
	}

	seg := firstNums[diffIdx]
	firstNum := first[seg[0]:seg[1]]
	lastSeg := lastNums[diffIdx]
	lastNum := last[lastSeg[0]:lastSeg[1]]
	if first[seg[1]:] != last[lastSeg[1]:] {
		return DerivedTemplate{}, fmt.Errorf("hosts %q and %q differ outside the numeric segment", first, last)
	}

	start, err := strconv.Atoi(firstNum)
	if err != nil {
		return DerivedTemplate{}, err
	}
	end, err := strconv.Atoi(lastNum)
	if err != nil {
		return DerivedTemplate{}, err
	}
	if end < start {
		return DerivedTemplate{}, fmt.Errorf("last index %d is before first index %d", end, start)
	}

	if end-start == math.MaxInt {
		return DerivedTemplate{}, fmt.Errorf("host range is too large")
	}
	width := padWidth(firstNum)
	// The saved {p1} template always starts at one.
	// Keep the observed start for the wizard preview.
	tmpl := first[:seg[0]] + placeholder(width) + first[seg[1]:]
	if resolveTemplate(tmpl, start-1) != first || resolveTemplate(tmpl, end-1) != last {
		return DerivedTemplate{}, fmt.Errorf("host template cannot reproduce both endpoints %q and %q", first, last)
	}

	return DerivedTemplate{
		HostTemplate: tmpl,
		Start:        start,
		Count:        end - start + 1,
		Width:        width,
	}, nil
}

func placeholder(width int) string {
	if width > 0 {
		return fmt.Sprintf("{p1:%02d}", width)
	}
	return "{p1}"
}

func padWidth(lit string) int {
	if len(lit) > 1 && lit[0] == '0' {
		return len(lit)
	}
	return 0
}
