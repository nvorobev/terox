package repl

// GUIHelpEntry is a stable, presentation-neutral view of the CLI help catalog.
type GUIHelpEntry struct {
	Name     string
	Aliases  []string
	Category string
	Syntax   string
	Summary  string
	Examples []string
	Risk     string
}

func GUIHelpCatalog() []GUIHelpEntry {
	out := make([]GUIHelpEntry, 0, len(helpEntries))
	for _, entry := range helpEntries {
		out = append(out, GUIHelpEntry{
			Name: entry.names[0], Aliases: append([]string(nil), entry.names...),
			Category: entry.category, Syntax: entry.syntax, Summary: entry.summary,
			Examples: append([]string(nil), entry.examples...), Risk: entry.risk,
		})
	}
	return out
}
