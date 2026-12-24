// Package db manages lazy per-shard connection pools and bounded query execution.
package db

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"terox/internal/cluster"
	"terox/internal/migration"
	"terox/internal/pgquery"
)

// Result holds rows or a command result from a single shard.
type Result struct {
	Columns []string
	// ColTypes and ColMods follow the order of Columns.
	ColTypes     []uint32
	ColMods      []int32
	Cols         []Column
	Rows         [][]any
	RowsAffected int64
	// Capture server identity on the connection that actually ran the query.
	ServerVersion string
	BackendPID    uint32
	// IsSelect distinguishes a row set, even an empty one, from a command tag.
	IsSelect bool
	// Truncated means at least one row was omitted.
	Truncated bool
	Duration  time.Duration
}

// ShardResult associates a result or error with its source shard.
type ShardResult struct {
	Shard  cluster.Shard
	Result *Result
	Err    error
}

// Manager owns connection pools shared by requests with the same connection profile.
type Manager struct {
	*poolState
	readStmtTimeout string
}

// WithReadTimeout borrows the same pools and close state, not the owner's timeout.
func (m *Manager) WithReadTimeout(t string) *Manager {
	return &Manager{poolState: m.poolState, readStmtTimeout: t}
}

type poolState struct {
	mu      sync.Mutex
	pools   map[string]*pgxpool.Pool
	budgets map[endpoint]*endpointBudget
	// Prevent background catalog loads from recreating pools after Close.
	closed bool
}

// SetReadTimeout sets the server-side statement timeout for subsequent reads.
func (m *Manager) SetReadTimeout(t string) {
	m.mu.Lock()
	m.readStmtTimeout = t
	m.mu.Unlock()
}

// ScopedReadTimeout temporarily overrides the timeout of a private session.
// Use WithReadTimeout before lending shared pools to another session.
func (m *Manager) ScopedReadTimeout(t string) func() {
	m.mu.Lock()
	previous := m.readStmtTimeout
	m.readStmtTimeout = t
	m.mu.Unlock()
	return func() { m.SetReadTimeout(previous) }
}

func (m *Manager) readTimeout() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readStmtTimeout
}

// NewManager creates a manager without opening any connections.
func NewManager() *Manager {
	return &Manager{poolState: &poolState{pools: map[string]*pgxpool.Pool{}, budgets: make(map[endpoint]*endpointBudget)}}
}

func poolKey(s cluster.Shard) string {
	// Normalize the mode exactly as the DSN builder does.
	ssl := s.SSLMode
	if ssl == "" {
		ssl = "disable"
	}
	// Include credentials and TLS settings so a profile change never reuses a stale connection.
	var b strings.Builder
	for _, part := range []string{s.Host, strconv.Itoa(s.Port), s.DB, s.User, s.Password, ssl, s.SSLRootCert, s.SSLCert, s.SSLKey, s.ConnectTimeout.String(), s.PassFile} {
		b.WriteString(part)
		b.WriteByte(0)
	}
	h := sha256.Sum256([]byte(b.String()))
	return string(h[:])
}

func dsn(s cluster.Shard) string {
	sslmode := s.SSLMode
	if sslmode == "" {
		sslmode = "disable"
	}
	u := url.URL{
		Scheme: "postgresql",
		User:   url.UserPassword(s.User, s.Password),
		Host:   net.JoinHostPort(s.Host, strconv.Itoa(s.Port)),
		Path:   "/" + s.DB,
	}
	q := url.Values{}
	q.Set("sslmode", sslmode)
	if s.SSLRootCert != "" {
		q.Set("sslrootcert", s.SSLRootCert)
	}
	if s.SSLCert != "" {
		q.Set("sslcert", s.SSLCert)
	}
	if s.SSLKey != "" {
		q.Set("sslkey", s.SSLKey)
	}
	if s.ConnectTimeout > 0 {
		// libpq takes whole seconds. A positive subsecond value must not become zero.
		secs := int(s.ConnectTimeout / time.Second)
		if secs < 1 {
			secs = 1
		}
		q.Set("connect_timeout", strconv.Itoa(secs))
	}
	if s.PassFile != "" {
		q.Set("passfile", s.PassFile)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// RedactDSN masks the password in a PostgreSQL URL.
func RedactDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return dsn
	}
	if _, hasPw := u.User.Password(); hasPw {
		u.User = url.UserPassword(u.User.Username(), "xxxxx")
	}
	return u.String()
}

func (m *Manager) pool(ctx context.Context, s cluster.Shard) (*pgxpool.Pool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := poolKey(s)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, errManagerClosed
	}
	if p, ok := m.pools[key]; ok {
		m.mu.Unlock()
		return p, nil
	}
	m.mu.Unlock()

	cfg, err := pgxpool.ParseConfig(dsn(s))
	if err != nil {
		// Parse errors can contain the raw DSN, including its password.
		raw := dsn(s)
		redacted := RedactDSN(raw)
		msg := strings.ReplaceAll(err.Error(), raw, redacted)
		if s.Password != "" {
			msg = strings.ReplaceAll(msg, s.Password, "***")
		}
		return nil, fmt.Errorf("invalid connection string for %s: %s", redacted, msg)
	}
	// rows.Values decodes JSON into interface{} by default, losing numbers
	// above 2^53. Preserve the wire JSON for both buffered and streamed reads.
	cfg.AfterConnect = func(_ context.Context, c *pgx.Conn) error {
		registerTimeCodecs(c.TypeMap())
		registerResultCodecs(c)
		decode := func(data []byte, dst any) error {
			if p, ok := dst.(*any); ok {
				*p = json.RawMessage(append([]byte(nil), data...))
				return nil
			}
			return json.Unmarshal(data, dst)
		}
		for _, pair := range []struct {
			elem     *pgtype.Type
			arrayOID uint32
		}{
			{&pgtype.Type{Name: "json", OID: pgtype.JSONOID, Codec: &pgtype.JSONCodec{Marshal: json.Marshal, Unmarshal: decode}}, pgtype.JSONArrayOID},
			{&pgtype.Type{Name: "jsonb", OID: pgtype.JSONBOID, Codec: &pgtype.JSONBCodec{Marshal: json.Marshal, Unmarshal: decode}}, pgtype.JSONBArrayOID},
		} {
			c.TypeMap().RegisterType(pair.elem)
			c.TypeMap().RegisterType(&pgtype.Type{Name: "_" + pair.elem.Name, OID: pair.arrayOID, Codec: &jsonArrayCodec{&pgtype.ArrayCodec{ElementType: pair.elem}}})
		}
		return nil
	}
	cfg.MinConns = 0
	cfg.MaxConns = 2
	m.budget(s).configure(cfg)
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.MaxConnLifetime = 30 * time.Minute
	// The simple protocol avoids named prepared statements across pooled transactions and keeps
	// a multi-statement migration on one backend.
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.ConnConfig.StatementCacheCapacity = 0
	cfg.ConnConfig.DescriptionCacheCapacity = 0
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["application_name"] = "terox"

	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	// Close may have run while the pool was being created outside the lock.
	if m.closed {
		m.mu.Unlock()
		p.Close()
		return nil, errManagerClosed
	}
	// A concurrent caller may already have published a pool.
	if existing, ok := m.pools[key]; ok {
		m.mu.Unlock()
		p.Close()
		return existing, nil
	}
	m.pools[key] = p
	m.mu.Unlock()
	return p, nil
}

var errManagerClosed = errors.New("database manager is closed")

// Close releases all pools and prevents future creation.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	pools := m.pools
	m.pools = map[string]*pgxpool.Pool{}
	m.mu.Unlock()

	for _, p := range pools {
		p.Close()
	}
}

// Exec materializes a single shard's result. Read-only queries run in a READ ONLY transaction
// that is always rolled back.
func (m *Manager) Exec(ctx context.Context, s cluster.Shard, sql string, readOnly bool) (*Result, error) {
	return m.ExecLimit(ctx, s, sql, readOnly, 0)
}

// ExecLimit bounds rows held in memory. Zero disables the limit.
func (m *Manager) ExecLimit(ctx context.Context, s cluster.Shard, sql string, readOnly bool, limit int) (*Result, error) {
	p, release, err := m.checkout(ctx, s)
	if err != nil {
		return nil, err
	}
	defer release()
	start := time.Now()

	if readOnly {
		res, err := m.execReadOnly(ctx, p, sql, limit)
		if res != nil {
			res.Duration = time.Since(start)
		}
		return res, err
	}

	res, err := m.execRows(ctx, p, sql, limit)
	if res != nil {
		res.Duration = time.Since(start)
	}
	return res, err
}

func (m *Manager) execReadOnly(ctx context.Context, p *pgxpool.Pool, sql string, limit int) (*Result, error) {
	tx, err := p.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()
	// SET LOCAL prevents the timeout from leaking to the next pool user.
	if t := m.readTimeout(); t != "" {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+strings.ReplaceAll(t, "'", "''")+"'"); err != nil {
			return nil, fmt.Errorf("could not set statement_timeout=%s (read aborted to avoid running unbounded): %w", t, err)
		}
	}
	res, err := scanRows(ctx, tx, sql, limit)
	// Capture backend identity without a separate round trip.
	if res != nil {
		if c := tx.Conn(); c != nil {
			pc := c.PgConn()
			res.BackendPID = pc.PID()
			res.ServerVersion = pc.ParameterStatus("server_version")
		}
	}
	return res, err
}

func hintParamError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "there is no parameter") ||
		strings.Contains(msg, "insufficient arguments") || strings.Contains(msg, "unused argument") {
		return fmt.Errorf("$N placeholders are not bound — terox does not bind query parameters; inline literal values into the SQL instead (underlying: %w)", err)
	}
	return err
}

func (m *Manager) execRows(ctx context.Context, p *pgxpool.Pool, sql string, limit int) (*Result, error) {
	return scanRows(ctx, p, sql, limit)
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func scanRows(ctx context.Context, q querier, sql string, limit int) (*Result, error) {
	rows, err := q.Query(ctx, sql)
	if err != nil {
		return nil, hintParamError(err)
	}
	defer rows.Close()

	registerArrayCodecs(rows)
	fields := rows.FieldDescriptions()
	cols := make([]string, len(fields))
	colTypes := make([]uint32, len(fields))
	colMods := make([]int32, len(fields))
	schema := make([]Column, len(fields))
	occ := make(map[string]int, len(fields))
	for i, f := range fields {
		name := string(f.Name)
		cols[i] = name
		colTypes[i] = f.DataTypeOID
		colMods[i] = f.TypeModifier
		schema[i] = Column{
			Name:           name,
			DataTypeOID:    f.DataTypeOID,
			TypeModifier:   f.TypeModifier,
			TypeName:       TypeName(f.DataTypeOID, f.TypeModifier),
			Format:         f.Format,
			SourceTableOID: f.TableOID,
			SourceAttr:     int16(f.TableAttributeNumber),
			Occurrence:     occ[name],
		}
		occ[name]++
	}

	var data [][]any
	truncated := false
	for rows.Next() {
		if limit > 0 && len(data) >= limit {
			// Only a row beyond the limit proves that the result was truncated.
			truncated = true
			break
		}
		vals, err := decodedValues(rows)
		if err != nil {
			return nil, err
		}
		// pgx can reuse buffers on the next iteration.
		row := make([]any, len(vals))
		copy(row, vals)
		data = append(data, row)
	}
	// Close drains the server response after an early break.
	// Check for late errors before reporting success.
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	tag := rows.CommandTag()
	return &Result{
		Columns:      cols,
		ColTypes:     colTypes,
		ColMods:      colMods,
		Cols:         schema,
		Rows:         data,
		RowsAffected: tag.RowsAffected(),
		IsSelect:     len(cols) > 0 || tag.Select(), // SELECT FROM ... can return zero-column rows.
		Truncated:    truncated,
	}, nil
}

// StreamRead calls onCols once and streams rows through onRow in a read-only transaction. Large
// exports need not fit in memory.
func (m *Manager) StreamRead(ctx context.Context, s cluster.Shard, sql string, onSchema func([]Column), onRow func([]any) error) error {
	p, release, err := m.checkout(ctx, s)
	if err != nil {
		return err
	}
	defer release()
	tx, err := p.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()
	if t := m.readTimeout(); t != "" {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+strings.ReplaceAll(t, "'", "''")+"'"); err != nil {
			return fmt.Errorf("could not set statement_timeout=%s (read aborted to avoid running unbounded): %w", t, err)
		}
	}
	rows, err := tx.Query(ctx, sql)
	if err != nil {
		return hintParamError(err)
	}
	defer rows.Close()

	registerArrayCodecs(rows)
	if onSchema != nil {
		fields := rows.FieldDescriptions()
		schema := make([]Column, len(fields))
		occ := make(map[string]int, len(fields))
		for i, f := range fields {
			name := string(f.Name)
			schema[i] = Column{
				Name:           name,
				DataTypeOID:    f.DataTypeOID,
				TypeModifier:   f.TypeModifier,
				TypeName:       TypeName(f.DataTypeOID, f.TypeModifier),
				Format:         f.Format,
				SourceTableOID: f.TableOID,
				SourceAttr:     int16(f.TableAttributeNumber),
				Occurrence:     occ[name],
			}
			occ[name]++
		}
		onSchema(schema)
	}
	for rows.Next() {
		vals, err := decodedValues(rows)
		if err != nil {
			return err
		}
		row := make([]any, len(vals))
		copy(row, vals)
		if err := onRow(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Fanout executes a query with bounded concurrency and returns results in shard order.
func (m *Manager) Fanout(ctx context.Context, shards []cluster.Shard, sql string, readOnly bool, concurrency int, perShardTimeout time.Duration) []ShardResult {
	return m.FanoutProgress(ctx, shards, sql, readOnly, concurrency, perShardTimeout, 0, nil)
}

// FanoutProgress applies a row limit per shard (zero for unlimited). Completion callbacks can
// run concurrently. Canceling ctx also stops in-flight queries.
func (m *Manager) FanoutProgress(ctx context.Context, shards []cluster.Shard, sql string, readOnly bool, concurrency int, perShardTimeout time.Duration, limit int, onDone func(done, total int, sr ShardResult)) []ShardResult {
	if concurrency <= 0 {
		concurrency = 16
	}
	results := make([]ShardResult, len(shards))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var completed int64

	for i, s := range shards {
		// Acquire before spawning so the concurrency limit also bounds waiting goroutines.
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			sr := ShardResult{Shard: s, Err: ctx.Err()}
			results[i] = sr
			if onDone != nil {
				onDone(int(atomic.AddInt64(&completed, 1)), len(shards), sr)
			}
			continue
		}
		wg.Add(1)
		go func(i int, s cluster.Shard) {
			defer wg.Done()
			defer func() { <-sem }()

			shardCtx := ctx
			cancel := context.CancelFunc(func() {})
			if perShardTimeout > 0 {
				shardCtx, cancel = context.WithTimeout(ctx, perShardTimeout)
			}
			defer cancel()

			res, err := m.ExecLimit(shardCtx, s, sql, readOnly, limit)
			sr := ShardResult{Shard: s, Result: res, Err: err}
			results[i] = sr
			if onDone != nil {
				onDone(int(atomic.AddInt64(&completed, 1)), len(shards), sr)
			}
		}(i, s)
	}
	wg.Wait()

	sort.SliceStable(results, func(i, j int) bool {
		return results[i].Shard.Position < results[j].Shard.Position
	})
	return results
}

// ExecScript runs statements in autocommit mode for commands such as CREATE INDEX CONCURRENTLY.
// It stops at the first error; earlier statements remain committed.
func (m *Manager) ExecScript(ctx context.Context, s cluster.Shard, statements []string) (int64, error) {
	p, release, err := m.checkout(ctx, s)
	if err != nil {
		return 0, err
	}
	defer release()
	var total int64
	for i, stmt := range statements {
		tag, err := p.Exec(ctx, stmt)
		index, table, concurrent, unique := indexCreation(stmt)
		if err == nil && index != "" {
			// IF NOT EXISTS may have skipped a leftover invalid index.
			err = (indexCheck{index: index, original: index, table: table, unique: unique}).verify(ctx, p)
		}
		if err != nil {
			cause := dispatchedWriteError(err)
			if concurrent && !errors.Is(cause, ErrUnconfirmed) {
				cause = fmt.Errorf("%w: check for an INVALID index before reapplying: %w", ErrUnconfirmed, cause)
			}
			if i > 0 {
				// A server error on this statement does not roll back earlier autocommits.
				return total, fmt.Errorf("%w: %d of %d statements committed; statement %d failed: %w", ErrUnconfirmed, i, len(statements), i+1, cause)
			}
			return total, fmt.Errorf("statement %d/%d failed: %w", i+1, len(statements), cause)
		}
		total += tag.RowsAffected()
	}
	return total, nil
}

// ExecOnce sends the script in one simple-protocol request. Splitting it across requests could
// lose role and timeout settings under transaction pooling.
func (m *Manager) ExecOnce(ctx context.Context, s cluster.Shard, sql string) (int64, error) {
	return m.execOnce(ctx, s, sql, false)
}

// ExecFile runs an unwrapped file. SET, temp tables and session locks must
// never reach the next borrower, even if a later statement fails.
func (m *Manager) ExecFile(ctx context.Context, s cluster.Shard, sql string) (int64, error) {
	return m.execOnce(ctx, s, sql, true)
}

func (m *Manager) execOnce(ctx context.Context, s cluster.Shard, sql string, isolated bool) (int64, error) {
	p, release, err := m.checkout(ctx, s)
	if err != nil {
		return 0, err
	}
	defer release()
	conn, err := p.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	c := conn.Conn()
	if isolated {
		c = conn.Hijack()
		defer func() {
			closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = c.Close(closeCtx)
		}()
	} else {
		defer conn.Release()
	}

	committed := false
	failed := func(err error) error {
		if committed {
			return fmt.Errorf("%w: earlier COMMIT succeeded; verify applied statements before retry: %w", ErrUnconfirmed, err)
		}
		// A top-level procedure may commit internally without a separate
		// COMMIT result tag. Its final ERROR cannot prove a rollback.
		if isolated && proceduralFile(sql) {
			return fmt.Errorf("%w: procedure may have committed; check the database before retry: %w", ErrUnconfirmed, err)
		}
		return dispatchedWriteError(err)
	}
	// Keep the transaction open on this connection until we know that
	// IF NOT EXISTS did not silently skip an unusable index.
	var checks []indexCheck
	if strings.Contains(strings.ToLower(sql), "index") {
		checks = indexChecks(sql)
	}
	guarded := !isolated && len(checks) > 0 && strings.HasPrefix(sql, "begin;\n") && strings.HasSuffix(sql, migration.CommitSuffix)
	if guarded {
		sql = strings.TrimSuffix(sql, migration.CommitSuffix)
	}
	pg := c.PgConn()
	mrr := pg.Exec(ctx, sql)
	var affected int64
	for mrr.NextResult() {
		rr := mrr.ResultReader()
		tag, err := rr.Close()
		if err != nil {
			_ = mrr.Close()
			return 0, failed(err)
		}
		if tag.String() == "COMMIT" || tag.String() == "PREPARE TRANSACTION" {
			committed = true
		}
		// A final SELECT does not contribute to the affected row count.
		if !tag.Select() {
			affected += tag.RowsAffected()
		}
	}
	if err := mrr.Close(); err != nil {
		return 0, failed(err)
	}
	if guarded && pg.TxStatus() != 'T' {
		return 0, fmt.Errorf("%w: no open transaction for index validation", ErrUnconfirmed)
	}
	if guarded || pg.TxStatus() == 'I' {
		for _, check := range checks {
			if err := check.verify(ctx, c); err != nil {
				if !guarded {
					return affected, fmt.Errorf("%w: %w", ErrUnconfirmed, err)
				}
				rbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if _, rbErr := c.Exec(rbCtx, "ROLLBACK"); rbErr != nil {
					return 0, fmt.Errorf("%w: %w; rollback: %w", ErrUnconfirmed, err, rbErr)
				}
				return 0, err
			}
		}
		if guarded {
			tag, err := c.Exec(ctx, "COMMIT")
			if err != nil {
				return 0, dispatchedWriteError(err)
			}
			if tag.String() != "COMMIT" {
				return 0, fmt.Errorf("index validation: unexpected commit status %s", tag)
			}
		}
	}
	if pg.TxStatus() != 'I' {
		rbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := c.Exec(rbCtx, "ROLLBACK")
		if err != nil {
			return 0, fmt.Errorf("%w: rollback of unfinished transaction: %w", ErrUnconfirmed, err)
		}
		err = errors.New("unfinished transaction rolled back; missing COMMIT")
		if committed {
			return 0, failed(err)
		}
		return 0, err
	}
	return affected, nil
}

func proceduralFile(sql string) bool {
	for _, tok := range pgquery.Lex(sql) {
		if tok.Kind == pgquery.Whitespace || tok.Kind == pgquery.Comment || tok.Text == ";" {
			continue
		}
		return strings.EqualFold(tok.Text, "do") || strings.EqualFold(tok.Text, "call")
	}
	return false
}

// CopyTo streams COPY TO STDOUT in a server-enforced read-only transaction.
func (m *Manager) CopyTo(ctx context.Context, s cluster.Shard, w io.Writer, sql string) (int64, error) {
	p, release, err := m.checkout(ctx, s)
	if err != nil {
		return 0, err
	}
	defer release()
	conn, err := p.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return 0, err
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()
	if t := m.readTimeout(); t != "" {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+strings.ReplaceAll(t, "'", "''")+"'"); err != nil {
			return 0, err
		}
	}
	tag, err := tx.Conn().PgConn().CopyTo(ctx, w, sql)
	if err != nil {
		// A failed COPY cannot report a reliable row count.
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// CopyFromTx applies session guards and COPY FROM STDIN in the same transaction.
func (m *Manager) CopyFromTx(ctx context.Context, s cluster.Shard, r io.Reader, sql string, setup []string) (int64, error) {
	p, release, err := m.checkout(ctx, s)
	if err != nil {
		return 0, err
	}
	defer release()
	conn, err := p.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()

	tx, err := conn.Begin(ctx)
	if err != nil {
		return 0, err
	}
	return copyInTransaction(ctx, tx, r, sql, setup)
}

func copyInTransaction(ctx context.Context, tx pgx.Tx, r io.Reader, sql string, setup []string) (int64, error) {
	committed := false
	defer func() {
		if committed {
			return
		}
		// Rollback must still work after the request context expires.
		rbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rbCtx)
	}()

	for _, stmt := range setup {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return 0, fmt.Errorf("copy setup %q failed: %w", stmt, err)
		}
	}

	tag, err := tx.Conn().PgConn().CopyFrom(ctx, r, sql)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		if errors.Is(err, pgx.ErrTxCommitRollback) {
			return 0, err
		}
		return 0, dispatchedWriteError(err)
	}
	committed = true
	return tag.RowsAffected(), nil
}

// ExecResult records the outcome of a write or migration on one shard.
type ExecResult struct {
	NotStarted bool // Canceled before the shard callback started.
	Shard      cluster.Shard
	Affected   int64
	Err        error
	Duration   time.Duration
}

// ForEachShard returns results in input order. With stopOnError, the first failure cancels
// pending and running work but cannot undo committed writes.
func (m *Manager) ForEachShard(ctx context.Context, shards []cluster.Shard, concurrency int, perShardTimeout time.Duration, stopOnError bool, fn func(context.Context, cluster.Shard) (int64, error)) []ExecResult {
	if concurrency <= 0 {
		concurrency = 16
	}
	groupCtx := ctx
	stop := context.CancelFunc(func() {})
	if stopOnError {
		groupCtx, stop = context.WithCancel(ctx)
	}
	defer stop()

	results := make([]ExecResult, len(shards))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, s := range shards {
		// Check cancellation first: select can otherwise pick a free slot even after
		// stop-on-error has canceled the group.
		select {
		case <-groupCtx.Done():
			results[i] = ExecResult{Shard: s, Err: groupCtx.Err(), NotStarted: true}
			continue
		default:
		}
		select {
		case sem <- struct{}{}:
		case <-groupCtx.Done():
			results[i] = ExecResult{Shard: s, Err: groupCtx.Err(), NotStarted: true}
			continue
		}
		wg.Add(1)
		go func(i int, s cluster.Shard) {
			defer wg.Done()
			defer func() { <-sem }()

			shardCtx := groupCtx
			cancel := context.CancelFunc(func() {})
			if perShardTimeout > 0 {
				shardCtx, cancel = context.WithTimeout(groupCtx, perShardTimeout)
			}
			defer cancel()

			start := time.Now()
			// The group may have stopped while this worker was waiting to run.
			var affected int64
			err := shardCtx.Err()
			notStarted := err != nil
			if !notStarted {
				affected, err = fn(shardCtx, s)
			}
			results[i] = ExecResult{Shard: s, Affected: affected, Err: err, Duration: time.Since(start), NotStarted: notStarted}
			if stopOnError && err != nil {
				stop()
			}
		}(i, s)
	}
	wg.Wait()

	sort.SliceStable(results, func(i, j int) bool {
		return results[i].Shard.Position < results[j].Shard.Position
	})
	return results
}

// Ping checks connectivity to a single shard.
func (m *Manager) Ping(ctx context.Context, s cluster.Shard) error {
	p, release, err := m.checkout(ctx, s)
	if err != nil {
		return err
	}
	defer release()
	return p.Ping(ctx)
}

// Keep binary values unambiguous in every output path (also valid UTF-8 bytes
// that look like a hex literal). pgx represents infinite dates as int8 sentinels.
func decodedValues(rows pgx.Rows) ([]any, error) {
	values, err := rows.Values()
	if err != nil {
		return nil, err
	}
	fields := rows.FieldDescriptions()
	for i, v := range values {
		switch x := v.(type) {
		case []byte:
			if fields[i].DataTypeOID == pgtype.ByteaOID {
				values[i] = fmt.Sprintf(`\x%x`, x)
			}
		case pgtype.InfinityModifier:
			values[i] = x.String()
		}
	}
	return values, nil
}
