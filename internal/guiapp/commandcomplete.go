package guiapp

type CommandCompletionRequest struct {
	CatalogRequest
	Line   string `json:"line"`
	Cursor int    `json:"cursor"` // byte offset
}

type CommandCompletion struct {
	Suffixes []string `json:"suffixes"`
	Replace  int      `json:"replace"` // runes before the cursor the suffixes complete
}

// CompleteCommand completes a Terox command line exactly like the terminal.
func (s *Service) CompleteCommand(req CommandCompletionRequest) (CommandCompletion, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return CommandCompletion{}, err
	}
	session, err := s.commandSession(cfg, mgr, &s.completeSession)
	if err != nil {
		return CommandCompletion{}, err
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	cat := s.catalogs[catalogKey(req.CatalogRequest)]
	target := ""
	if req.Service != "" && req.Storage != "" {
		target = targetString(req.Service, req.Storage, req.Selector)
	}
	suffixes, replace, err := session.Complete(target, req.Line, req.Cursor, cat)
	if err != nil {
		return CommandCompletion{}, err
	}
	if suffixes == nil {
		suffixes = []string{}
	}
	return CommandCompletion{Suffixes: suffixes, Replace: replace}, nil
}
