#!/bin/sh
# Throwaway PostgreSQL instances for the live tests (make live).
#
#   scripts/live-db.sh up     start them and load the fixtures
#   scripts/live-db.sh down   stop them and delete the data
#
# Ports match the tests: 55432 (shard_0..2 + master), 6432 (ro_user, shard_0..1;
# where CI would put pgbouncer) and 5433 (terox_test with pg_stat_statements).
# Everything listens on 127.0.0.1 with trust auth and lives in $TEROX_LIVE_DIR.
set -eu

ROOT=${TEROX_LIVE_DIR:-${TMPDIR:-/tmp}/terox-live}
DIR="$ROOT/terox-postgres"
MARKER="$DIR/.terox-live-v1"
PORTS="55432 6432 5433"

need() { command -v "$1" >/dev/null 2>&1 || { echo "live-db: $1 not found on PATH (install PostgreSQL)" >&2; exit 1; }; }

sql() { psql -X -h 127.0.0.1 -p "$1" -U postgres -v ON_ERROR_STOP=1 -q "$2" -c "$3"; }

up() {
	need initdb; need pg_ctl; need psql
	for port in $PORTS; do
		if nc -z 127.0.0.1 "$port" 2>/dev/null; then
			echo "live-db: port $port is busy — run '$0 down' or free it" >&2
			exit 1
		fi
	done
	umask 077
	mkdir -p "$ROOT"
	mkdir "$DIR" || { echo "live-db: refusing to replace existing $DIR" >&2; exit 1; }
	printf '%s\n' terox-live-v1 > "$MARKER"
	trap 'down' EXIT
	for port in $PORTS; do
		initdb -D "$DIR/$port" --auth=trust --username=postgres --no-locale --encoding=UTF8 >/dev/null
		pg_ctl -D "$DIR/$port" -l "$DIR/$port.log" -w start \
			-o "-h 127.0.0.1 -p $port -c unix_socket_directories='' -c shared_preload_libraries=pg_stat_statements" >/dev/null
	done

	# 55432: the multi-shard fixture
	sql 55432 postgres "create role _fa"
	for db in shard_0 shard_1 shard_2 master; do sql 55432 postgres "create database $db"; done
	for db in shard_0 shard_1 shard_2; do
		sql 55432 "$db" "create schema items;
			create table items.users(id int primary key, status text);
			insert into items.users select g, 'a' from generate_series(1, 50) g;
			grant usage on schema items to _fa;
			grant all on all tables in schema items to _fa;"
	done
	sql 55432 master "create table public.orders(id int primary key, customer_id int);
		create table public.customers(id int primary key, name text);
		create view public.order_summary as select customer_id, count(*) from public.orders group by 1;
		create schema items;
		create table items.products(id int primary key, sku text);
		create index products_sku_idx on items.products(sku);
		create table items.categories(id int primary key, name text);
		create function items.discounted_price(p numeric) returns numeric language sql as 'select p * 0.9';
		create schema billing;
		create table billing.invoices(id int primary key, amount numeric);
		create table billing.payments(id int primary key, invoice_id int);
		create schema analytics;
		create materialized view analytics.daily_stats as select now()::date as day, 1 as n;"

	# 6432: a read-only user, as behind pgbouncer
	sql 6432 postgres "create role ro_user login password 'ropass'"
	for db in shard_0 shard_1; do
		sql 6432 postgres "create database $db"
		sql 6432 "$db" "create table public.items(item_id bigint primary key, name text, price numeric(12,2));
			create schema items;
			create table items.items(item_id bigint primary key, name text);
			grant usage on schema items to ro_user;
			grant select on all tables in schema public, items to ro_user;"
	done

	# 5433: single test database
	sql 5433 postgres "create database terox_test"
	sql 5433 terox_test "create extension pg_stat_statements"
	trap - EXIT
	echo "live-db: up in $DIR (ports $PORTS)"
}

down() {
	[ -e "$DIR" ] || return 0
	if [ -L "$DIR" ] || [ -L "$MARKER" ] || [ ! -f "$MARKER" ] || [ "$(cat "$MARKER")" != terox-live-v1 ]; then
		echo "live-db: not a Terox fixture: $DIR" >&2
		return 1
	fi
	for port in $PORTS; do
		if [ -f "$DIR/$port/postmaster.pid" ]; then
			pg_ctl -D "$DIR/$port" -m fast -w stop >/dev/null || return 1
		fi
	done
	rm -rf -- "$DIR"
	echo "live-db: down"
}

case "${1:-}" in
	up) up ;;
	down) down ;;
	*) echo "usage: $0 up|down" >&2; exit 2 ;;
esac
