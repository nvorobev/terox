// Package ui defines terminal styles for Terox.
package ui

import (
	"os"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
)

// Enabled reports whether stdout is a terminal.
// Table rendering needs an explicit color decision.
var Enabled = isatty.IsTerminal(os.Stdout.Fd()) || isatty.IsCygwinTerminal(os.Stdout.Fd())

var (
	Service = lipgloss.NewStyle().Foreground(lipgloss.Color("#3fd07a")).Bold(true)
	Shard   = lipgloss.NewStyle().Foreground(lipgloss.Color("#6fe39b"))
	Safe    = lipgloss.NewStyle().Foreground(lipgloss.Color("#6fe39b"))
	// Production and write mode share the warning color.
	Danger  = lipgloss.NewStyle().Foreground(lipgloss.Color("#ff5f5f")).Bold(true)
	Timeout = lipgloss.NewStyle().Foreground(lipgloss.Color("#e3b341"))
	Arrow   = lipgloss.NewStyle().Foreground(lipgloss.Color("#3fd07a")).Bold(true)
	Dim     = lipgloss.NewStyle().Foreground(lipgloss.Color("#7d8590"))
)
