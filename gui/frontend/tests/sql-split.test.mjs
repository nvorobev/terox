import test from 'node:test'
import assert from 'node:assert/strict'
import { splitStatements, statementAt } from '../src/sql-split.js'

test('semicolons inside strings, identifiers, dollar bodies and comments do not split', () => {
  const source = `select ';' as a, "x;y" from t; -- tail; comment
/* block; */ do $body$ begin perform 1; end $body$;
select E'it\\'s; fine'`
  const parts = splitStatements(source).map((part) => part.text)
  assert.equal(parts.length, 3)
  assert.equal(parts[0], `select ';' as a, "x;y" from t`)
  assert.match(parts[1], /^-- tail; comment\n\/\* block; \*\/ do \$body\$ begin perform 1; end \$body\$$/)
  assert.equal(parts[2], `select E'it\\'s; fine'`)
})

test('comment-only and empty fragments are not statements', () => {
  assert.deepEqual(splitStatements(' ;; -- nothing\n; select 1 ;').map((part) => part.text), ['select 1'])
})

test('typed literals ending in e, nested block comments and dollar identifiers split safely', () => {
  const parts = splitStatements("select date'2026-01-01\\'; select a$$, b$$ from t; /* outer /* inner */ tail */").map((part) => part.text)
  assert.deepEqual(parts, ["select date'2026-01-01\\'", 'select a$$, b$$ from t'])
})

test('the cursor picks its statement, and the one just closed by a semicolon', () => {
  const source = 'select 1;\nselect 2;\n\nselect 3'
  assert.equal(statementAt(source, 3).text, 'select 1')
  assert.equal(statementAt(source, 9).text, 'select 1')
  assert.equal(statementAt(source, 14).text, 'select 2')
  assert.equal(statementAt(source, 20).text, 'select 2')
  assert.equal(statementAt(source, source.length).text, 'select 3')
  assert.equal(statementAt('  ', 1), null)
})

test('long and Unicode dollar tags keep semicolons and cursor positions', () => {
  for (const tag of ['тег', 'Long'.repeat(40)]) {
    const first = 'select $' + tag + '$a;b$' + tag + '$'
    const source = first + '; select 2'
    assert.deepEqual(splitStatements(source).map(part => part.text), [first, 'select 2'])
    assert.equal(statementAt(source, source.indexOf('b$')).text, first)
  }
})

test('CR, LF and CRLF end a line comment; trailing comments are not statements', () => {
  for (const end of ['\r', '\n', '\r\n']) {
    const sql = `select 1 --comment${end}; select 1/0; -- end`
    assert.deepEqual(splitStatements(sql).map(s => s.text), ['select 1 --comment', 'select 1/0'])
    assert.equal(statementAt(sql, sql.indexOf('1/0')).text, 'select 1/0')
    assert.equal(splitStatements(`-- leading${end}select 1; /* end */`).length, 1)
  }
})
