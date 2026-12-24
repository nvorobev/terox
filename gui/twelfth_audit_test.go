package main

import (
	"strings"
	"testing"

	"terox/internal/guiapp"
)

func TestLiveTwelfthDesktop(t *testing.T) {
	a := testDesktopApp(t)
	t.Run("disconnect", func(t *testing.T) {
		req := guiapp.CatalogRequest{Service: "audit", Storage: "local", Selector: "all"}
		complete := func(target guiapp.CatalogRequest, line string) []string {
			t.Helper()
			res, err := a.CompleteCommand(guiapp.CommandCompletionRequest{CatalogRequest: target, Line: line, Cursor: len(line)})
			if err != nil {
				t.Fatal(err)
			}
			return res.Suffixes
		}
		const line = `\shard shard_`
		if got := complete(req, line); len(got) != 3 {
			t.Fatal(got)
		}
		if got := complete(guiapp.CatalogRequest{}, line); len(got) != 0 {
			t.Error("disconnected view still offers shards", got)
		}
		if got := complete(guiapp.CatalogRequest{}, `\cou`); len(got) == 0 {
			t.Error("missing command names")
		}
	})
	t.Run("registration", func(t *testing.T) {
		req := guiapp.ClusterRegistration{Service: "extra", Storage: "local", FirstHost: "localhost", Database: "shard_0", Port: 55432, User: "postgres", SSLMode: "disable"}
		if p, err := a.PreviewCluster(req); err != nil || p.Count != 1 {
			t.Fatal(p, err)
		}
		if _, err := a.AddCluster(req); err == nil || !strings.Contains(err.Error(), "confirmation") {
			t.Fatal(err)
		}
		req.Confirmation = "add"
		if _, err := a.AddCluster(req); err != nil {
			t.Fatal(err)
		}
		if shards, err := a.Shards(req.Service, req.Storage); err != nil || len(shards) != 1 {
			t.Fatal(shards, err)
		}
	})
	t.Run("invalid", func(t *testing.T) {
		if _, err := a.ExportResult("raw", nil, nil, nil); err == nil {
			t.Error("invalid export format")
		}
		if _, err := a.ApplyMigration(guiapp.MigrationApplyRequest{}); err == nil {
			t.Error("empty migration")
		}
	})
}
