package catalog

// Shared catalog expressions for pg_attribute a, pg_class c and pg_index i.
// Compare definitions, never sequence counters or database-local OIDs.
const ColumnCollation = `coalesce((SELECT format(' COLLATE %I.%I', ns.nspname, coll.collname)
 FROM pg_catalog.pg_collation coll JOIN pg_catalog.pg_namespace ns ON ns.oid=coll.collnamespace
 JOIN pg_catalog.pg_type typ ON typ.oid=a.atttypid
 WHERE coll.oid=a.attcollation AND coll.oid<>typ.typcollation), '')`

const IdentityOptions = `CASE WHEN a.attidentity<>'' THEN coalesce((
 SELECT format(' (START WITH %s INCREMENT BY %s MINVALUE %s MAXVALUE %s CACHE %s %s)',
   seqstart,seqincrement,seqmin,seqmax,seqcache,CASE WHEN seqcycle THEN 'CYCLE' ELSE 'NO CYCLE' END)
 FROM pg_catalog.pg_depend dep JOIN pg_catalog.pg_sequence seq ON seq.seqrelid=dep.objid
 WHERE dep.refclassid='pg_catalog.pg_class'::regclass AND dep.classid=dep.refclassid
 AND dep.refobjid=a.attrelid AND dep.refobjsubid=a.attnum AND dep.deptype='i'
 ), '') ELSE '' END`

const IndexState = `CASE WHEN i.indisvalid THEN '' ELSE ' /* INVALID */' END
 || CASE WHEN i.indisready THEN '' ELSE ' /* NOT READY */' END
 || CASE WHEN i.indislive THEN '' ELSE ' /* NOT LIVE */' END`

const Persistence = `CASE c.relpersistence WHEN 'u' THEN ' UNLOGGED' WHEN 't' THEN ' TEMPORARY' ELSE '' END`
