package guiapp

// Bootstrap is the non-secret state required to render the application shell.
type Bootstrap struct {
	ConfigPath        string        `json:"configPath"`
	Services          []ServiceInfo `json:"services"`
	Findings          []FindingInfo `json:"findings"`
	StatementTimeout  string        `json:"statementTimeout"`
	QueryTimeout      string        `json:"queryTimeout"`
	MaxRows           int           `json:"maxRows"`
	FanoutConcurrency int           `json:"fanoutConcurrency"`
	WriteModeDefault  bool          `json:"writeModeDefault"`
	AutoKeymap        bool          `json:"autoKeymap"`
	Timing            bool          `json:"timing"`
	Impact            bool          `json:"impact"`
	Suggest           bool          `json:"suggest"`
	Expanded          bool          `json:"expanded"`
}

type ServiceInfo struct {
	Name     string        `json:"name"`
	Storages []StorageInfo `json:"storages"`
}

type StorageInfo struct {
	Service      string `json:"service"`
	Name         string `json:"name"`
	Count        int    `json:"count"`
	Prod         bool   `json:"prod"`
	User         string `json:"user"`
	HostTemplate string `json:"hostTemplate"`
	DBTemplate   string `json:"dbTemplate"`
}

type FindingInfo struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Path     string `json:"path,omitempty"`
	Message  string `json:"message"`
}

type ShardInfo struct {
	Position int    `json:"position"`
	Label    string `json:"label"`
	Database string `json:"database"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
}

type QueryRequest struct {
	Generation   uint64 `json:"generation,omitempty"`
	Service      string `json:"service"`
	Storage      string `json:"storage"`
	Selector     string `json:"selector"`
	SQL          string `json:"sql"`
	WriteMode    bool   `json:"writeMode"`
	Confirmation string `json:"confirmation"`
	// RunID names this execution so that several SQL tabs can run and be
	// cancelled independently. Empty means the single legacy run.
	RunID string `json:"runId"`
}

// QueryPlan is a side-effect-free explanation of how Execute will treat SQL.
type QueryPlan struct {
	Generation       uint64   `json:"generation"`
	IsWrite          bool     `json:"isWrite"`
	Risk             string   `json:"risk"`
	Refused          bool     `json:"refused"`
	Refusal          string   `json:"refusal,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
	Prod             bool     `json:"prod"`
	NonTransactional bool     `json:"nonTransactional"`
	TargetCount      int      `json:"targetCount"`
	Confirmation     string   `json:"confirmation,omitempty"`
}

type QueryProgress struct {
	RunID string `json:"runId"`
	// Status, Columns and Rows carry the answer of the shard that just finished,
	// so the GUI can show rows while slower shards are still running. Rows are
	// capped; the final QueryResponse always has the complete merged result.
	Status  *ShardStatus `json:"status,omitempty"`
	Columns []string     `json:"columns,omitempty"`
	Rows    [][]any      `json:"rows,omitempty"`
	Done    int          `json:"done"`
	Total   int          `json:"total"`
	Failed  int          `json:"failed"`
	Shard   string       `json:"shard"`
}

type QueryResponse struct {
	IsWrite        bool                   `json:"isWrite,omitempty"`
	ColumnTypes    []string               `json:"columnTypes,omitempty"`
	ArrayInfo      map[int]map[int]string `json:"arrayInfo,omitempty"`
	SchemaMismatch bool                   `json:"schemaMismatch,omitempty"`
	JSONKinds      []string               `json:"jsonKinds,omitempty"`
	Columns        []string               `json:"columns"`
	Rows           [][]any                `json:"rows"`
	Shards         []ShardStatus          `json:"shards"`
	DurationMS     int64                  `json:"durationMs"`
	Truncated      bool                   `json:"truncated"`
	Partial        bool                   `json:"partial"`
	Cancelled      bool                   `json:"cancelled"`
}

type ShardStatus struct {
	Label      string `json:"label"`
	Database   string `json:"database"`
	State      string `json:"state"`
	Rows       int    `json:"rows"`
	Affected   int64  `json:"affected"`
	DurationMS int64  `json:"durationMs"`
	Error      string `json:"error,omitempty"`
	SQLState   string `json:"sqlState,omitempty"`
}

type CatalogRequest struct {
	Refresh  bool   `json:"refresh,omitempty"`
	Service  string `json:"service"`
	Storage  string `json:"storage"`
	Selector string `json:"selector"`
}

type CatalogStatus struct {
	Ready       bool   `json:"ready"`
	Relations   int    `json:"relations"`
	Functions   int    `json:"functions"`
	Schemas     int    `json:"schemas"`
	Shards      int    `json:"shards"`
	Degraded    bool   `json:"degraded"`
	Description string `json:"description"`
}

type CompletionRequest struct {
	CatalogRequest
	SQL    string `json:"sql"`
	Cursor int    `json:"cursor"`
}

type CompletionResponse struct {
	ReplaceStart int                   `json:"replaceStart"`
	Candidates   []CompletionCandidate `json:"candidates"`
}

type CompletionCandidate struct {
	Label    string `json:"label"`
	Insert   string `json:"insert"`
	Detail   string `json:"detail"`
	Coverage string `json:"coverage,omitempty"`
	Kind     string `json:"kind"`
}

type MigrationPreviewRequest struct {
	Service  string `json:"service"`
	Storage  string `json:"storage"`
	Selector string `json:"selector"`
	Name     string `json:"name"`
	SQL      string `json:"sql"`
	Canary   bool   `json:"canary"`
	Batch    int    `json:"batch"`
	Resume   bool   `json:"resume"`
	Force    bool   `json:"force"`
}

type MigrationPreview struct {
	Text string `json:"text"`
}

// MigrationApplyRequest applies exactly one rollout stage. Calling it again
// with Resume=true continues with the next pending batch from the local Terox
// ledger. This gives the GUI a real inspection barrier after the canary and
// every batch instead of silently rolling through the whole cluster.
type MigrationApplyRequest struct {
	PlanToken    string `json:"planToken"`
	Service      string `json:"service"`
	Storage      string `json:"storage"`
	Selector     string `json:"selector"`
	Name         string `json:"name"`
	SQL          string `json:"sql"`
	Canary       bool   `json:"canary"`
	Batch        int    `json:"batch"`
	Resume       bool   `json:"resume"`
	Force        bool   `json:"force"`
	WriteMode    bool   `json:"writeMode"`
	Confirmation string `json:"confirmation"`
	RunID        string `json:"runId"`
}

type MigrationApplyResponse struct {
	Name          string        `json:"name"`
	Checksum      string        `json:"checksum"`
	Stage         int           `json:"stage"`
	StageTotal    int           `json:"stageTotal"`
	Applied       int           `json:"applied"`
	Failed        int           `json:"failed"`
	Skipped       int           `json:"skipped"`
	Remaining     int           `json:"remaining"`
	Completed     bool          `json:"completed"`
	NonAtomic     bool          `json:"nonAtomic"`
	DurationMS    int64         `json:"durationMs"`
	Shards        []ShardStatus `json:"shards"`
	PendingShards []string      `json:"pendingShards,omitempty"`
}

type ToolRequest struct {
	Service  string `json:"service"`
	Storage  string `json:"storage"`
	Selector string `json:"selector"`
	Command  string `json:"command"`
}

type ToolResponse struct {
	Generation   uint64 `json:"generation,omitempty"`
	FileChecksum string `json:"fileChecksum,omitempty"`
	Text         string `json:"text"`
	Selector     string `json:"selector,omitempty"`
	// Blocks is the same output in reading order, with every table as data so
	// the GUI can sort it, copy cells and attach row actions.
	Blocks []ToolBlock `json:"blocks,omitempty"`
}

// ToolBlock is either free text (Kind "text") or one table (Kind "table").
type ToolBlock struct {
	Kind    string     `json:"kind"`
	Text    string     `json:"text,omitempty"`
	Columns []string   `json:"columns,omitempty"`
	Rows    [][]string `json:"rows,omitempty"`
}

type GuardedCommandRequest struct {
	Generation   uint64 `json:"generation,omitempty"`
	Service      string `json:"service"`
	Storage      string `json:"storage"`
	Selector     string `json:"selector"`
	Command      string `json:"command"`
	Confirmation string `json:"confirmation"`
	WriteMode    bool   `json:"writeMode"`
}

type BindQueryRequest struct {
	SQL    string            `json:"sql"`
	Values map[string]string `json:"values"`
}

type DatabaseTree struct {
	Schemas []SchemaNode `json:"schemas"`
}

type SchemaNode struct {
	Name      string         `json:"name"`
	Relations []RelationNode `json:"relations"`
}

type RelationNode struct {
	Schema   string       `json:"schema"`
	Name     string       `json:"name"`
	Kind     string       `json:"kind"`
	Coverage string       `json:"coverage,omitempty"`
	Columns  []ColumnNode `json:"columns,omitempty"`
}

type ColumnNode struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type RuntimeSettings struct {
	ConfigPath        string `json:"configPath"`
	StatementTimeout  string `json:"statementTimeout"`
	LockTimeout       string `json:"lockTimeout"`
	QueryTimeout      string `json:"queryTimeout"`
	MigrationTimeout  string `json:"migrationTimeout"`
	MaxRows           int    `json:"maxRows"`
	FanoutMode        string `json:"fanoutMode"`
	FanoutConcurrency int    `json:"fanoutConcurrency"`
	WriteErrorMode    string `json:"writeErrorMode"`
	WriteModeDefault  bool   `json:"writeModeDefault"`
	AutoKeymap        bool   `json:"autoKeymap"`
	Timing            bool   `json:"timing"`
	Impact            bool   `json:"impact"`
	Suggest           bool   `json:"suggest"`
	Expanded          bool   `json:"expanded"`
}

type SettingsUpdateRequest struct {
	RuntimeSettings
	Persist bool `json:"persist"`
}

type SettingsUpdateResponse struct {
	Settings   RuntimeSettings `json:"settings"`
	BackupPath string          `json:"backupPath,omitempty"`
}

type SavedQuery struct {
	Name string `json:"name"`
	SQL  string `json:"sql"`
}

type Capability struct {
	Name     string   `json:"name"`
	Aliases  []string `json:"aliases"`
	Category string   `json:"category"`
	Syntax   string   `json:"syntax"`
	Summary  string   `json:"summary"`
	Examples []string `json:"examples"`
	Risk     string   `json:"risk,omitempty"`
}

type ClusterRegistration struct {
	Service       string `json:"service"`
	Storage       string `json:"storage"`
	FirstHost     string `json:"firstHost"`
	LastHost      string `json:"lastHost"`
	Port          int    `json:"port"`
	Database      string `json:"database"`
	User          string `json:"user"`
	Password      string `json:"password"`
	PasswordEnv   string `json:"passwordEnv"`
	PassFile      string `json:"passFile"`
	Prod          bool   `json:"prod"`
	SSLMode       string `json:"sslMode"`
	MigrationRole string `json:"migrationRole"`
	Confirmation  string `json:"confirmation"`
}

type ClusterPreview struct {
	HostTemplate string `json:"hostTemplate"`
	Count        int    `json:"count"`
	First        string `json:"first"`
	Last         string `json:"last"`
	BackupPath   string `json:"backupPath,omitempty"`
}

// ShardHealth is the reachability of one targeted shard.
type ShardHealth struct {
	Position  int    `json:"position"`
	Label     string `json:"label"`
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}
