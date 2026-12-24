package wizard

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"terox/internal/config"
)

func TestCoverageWizard(t *testing.T) {
	// Enter data through the real bound fields, without a controlling terminal.
	for _, tc := range []struct {
		name, first, last, answer, want string
		count                           int
	}{
		{"single", "localhost", "", "y", "", 1},
		{"many", "host01", "host08", "y", "", 8},
		{"offset", "host03", "host06", "y", "start", 0},
		{"cancel", "localhost", "", "n", "cancelled", 0},
		{"range", "host01", "other02", "y", "host", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			cfg, err := config.Load(path)
			if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			runner := func(f *huh.Form) error {
				if _, ok := f.GetFocusedField().(*huh.Confirm); ok {
					return f.WithAccessible(true).WithOutput(io.Discard).WithInput(strings.NewReader(tc.answer + "\n")).Run()
				}
				for group, values := range [][]string{{"svc", "db"}, {tc.first, tc.last}, {"55432", "shard_{p}", "postgres"}} {
					if group != 0 {
						f.NextGroup()
					}
					for i, value := range values {
						if i != 0 {
							f.NextField()
						}
						field := f.GetFocusedField()
						field.Focus()
						field.Update(tea.KeyMsg{Type: tea.KeyEnd})
						field.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
						field.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)})
						if field.GetValue() != value {
							t.Fatalf("expected %q, got %v", value, field.GetValue())
						}
					}
				}
				return nil
			}
			svc, db, err := run(cfg, runner)
			if tc.want != "" {
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), tc.want) {
					t.Error(err)
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("cancelled registration wrote configuration")
				}
				return
			}
			if err != nil || svc != "svc" || db != "db" {
				t.Fatal(svc, db, err)
			}
			disk, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			st := disk.Services[svc].Storages[db]
			if st.Count != tc.count || st.User != "postgres" || st.Port != 55432 {
				t.Fatal(st)
			}
			if _, _, err := run(cfg, runner); err == nil {
				t.Fatal("duplicate accepted")
			}
		})
	}
	if _, _, err := run(&config.Config{}, func(*huh.Form) error { return huh.ErrUserAborted }); !errors.Is(err, huh.ErrUserAborted) {
		t.Fatal(err)
	}
}
func TestCoverageWizardValidators(t *testing.T) {
	for _, p := range []string{"0", "-1", "bad", "65536"} {
		if validPort(p) == nil {
			t.Error(p)
		}
	}
	if validPort(" 65535 ") != nil || nonEmpty("host")(" \t") == nil || nonEmpty("host")("db") != nil {
		t.Fatal("field validation")
	}
}
