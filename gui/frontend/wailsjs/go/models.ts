export namespace explain {

	export class Finding {
	    rule: string;
	    severity: string;
	    node?: string;
	    title: string;
	    evidence?: string[];
	    hypothesis?: string;
	    checks?: string[];
	    actions?: string[];
	    confidence: number;
	    impact?: string;

	    static createFrom(source: any = {}) {
	        return new Finding(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rule = source["rule"];
	        this.severity = source["severity"];
	        this.node = source["node"];
	        this.title = source["title"];
	        this.evidence = source["evidence"];
	        this.hypothesis = source["hypothesis"];
	        this.checks = source["checks"];
	        this.actions = source["actions"];
	        this.confidence = source["confidence"];
	        this.impact = source["impact"];
	    }
	}
	export class PlanNode {
	    id: number;
	    label: string;
	    type: string;
	    detail?: string;
	    relation?: string;
	    index?: string;
	    cost: number;
	    selfCost: number;
	    planRows: number;
	    analyzed: boolean;
	    actualRows: number;
	    loops: number;
	    totalMs: number;
	    selfMs: number;
	    share: number;
	    misestimate: number;
	    under: boolean;
	    rowsRemoved: number;
	    conditions?: string[];
	    notes?: string[];
	    children?: PlanNode[];

	    static createFrom(source: any = {}) {
	        return new PlanNode(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.type = source["type"];
	        this.detail = source["detail"];
	        this.relation = source["relation"];
	        this.index = source["index"];
	        this.cost = source["cost"];
	        this.selfCost = source["selfCost"];
	        this.planRows = source["planRows"];
	        this.analyzed = source["analyzed"];
	        this.actualRows = source["actualRows"];
	        this.loops = source["loops"];
	        this.totalMs = source["totalMs"];
	        this.selfMs = source["selfMs"];
	        this.share = source["share"];
	        this.misestimate = source["misestimate"];
	        this.under = source["under"];
	        this.rowsRemoved = source["rowsRemoved"];
	        this.conditions = source["conditions"];
	        this.notes = source["notes"];
	        this.children = this.convertValues(source["children"], PlanNode);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace guiapp {

	export class BindQueryRequest {
	    sql: string;
	    values: Record<string, string>;

	    static createFrom(source: any = {}) {
	        return new BindQueryRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sql = source["sql"];
	        this.values = source["values"];
	    }
	}
	export class FindingInfo {
	    code: string;
	    severity: string;
	    path?: string;
	    message: string;

	    static createFrom(source: any = {}) {
	        return new FindingInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.severity = source["severity"];
	        this.path = source["path"];
	        this.message = source["message"];
	    }
	}
	export class StorageInfo {
	    service: string;
	    name: string;
	    count: number;
	    prod: boolean;
	    user: string;
	    hostTemplate: string;
	    dbTemplate: string;

	    static createFrom(source: any = {}) {
	        return new StorageInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.service = source["service"];
	        this.name = source["name"];
	        this.count = source["count"];
	        this.prod = source["prod"];
	        this.user = source["user"];
	        this.hostTemplate = source["hostTemplate"];
	        this.dbTemplate = source["dbTemplate"];
	    }
	}
	export class ServiceInfo {
	    name: string;
	    storages: StorageInfo[];

	    static createFrom(source: any = {}) {
	        return new ServiceInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.storages = this.convertValues(source["storages"], StorageInfo);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Bootstrap {
	    configPath: string;
	    services: ServiceInfo[];
	    findings: FindingInfo[];
	    statementTimeout: string;
	    queryTimeout: string;
	    maxRows: number;
	    fanoutConcurrency: number;
	    writeModeDefault: boolean;
	    autoKeymap: boolean;
	    timing: boolean;
	    impact: boolean;
	    suggest: boolean;
	    expanded: boolean;

	    static createFrom(source: any = {}) {
	        return new Bootstrap(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.configPath = source["configPath"];
	        this.services = this.convertValues(source["services"], ServiceInfo);
	        this.findings = this.convertValues(source["findings"], FindingInfo);
	        this.statementTimeout = source["statementTimeout"];
	        this.queryTimeout = source["queryTimeout"];
	        this.maxRows = source["maxRows"];
	        this.fanoutConcurrency = source["fanoutConcurrency"];
	        this.writeModeDefault = source["writeModeDefault"];
	        this.autoKeymap = source["autoKeymap"];
	        this.timing = source["timing"];
	        this.impact = source["impact"];
	        this.suggest = source["suggest"];
	        this.expanded = source["expanded"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Capability {
	    name: string;
	    aliases: string[];
	    category: string;
	    syntax: string;
	    summary: string;
	    examples: string[];
	    risk?: string;

	    static createFrom(source: any = {}) {
	        return new Capability(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.aliases = source["aliases"];
	        this.category = source["category"];
	        this.syntax = source["syntax"];
	        this.summary = source["summary"];
	        this.examples = source["examples"];
	        this.risk = source["risk"];
	    }
	}
	export class CatalogRequest {
	    refresh?: boolean;
	    service: string;
	    storage: string;
	    selector: string;

	    static createFrom(source: any = {}) {
	        return new CatalogRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.refresh = source["refresh"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	    }
	}
	export class CatalogStatus {
	    ready: boolean;
	    relations: number;
	    functions: number;
	    schemas: number;
	    shards: number;
	    degraded: boolean;
	    description: string;

	    static createFrom(source: any = {}) {
	        return new CatalogStatus(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ready = source["ready"];
	        this.relations = source["relations"];
	        this.functions = source["functions"];
	        this.schemas = source["schemas"];
	        this.shards = source["shards"];
	        this.degraded = source["degraded"];
	        this.description = source["description"];
	    }
	}
	export class ClusterPreview {
	    hostTemplate: string;
	    count: number;
	    first: string;
	    last: string;
	    backupPath?: string;

	    static createFrom(source: any = {}) {
	        return new ClusterPreview(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hostTemplate = source["hostTemplate"];
	        this.count = source["count"];
	        this.first = source["first"];
	        this.last = source["last"];
	        this.backupPath = source["backupPath"];
	    }
	}
	export class ClusterRegistration {
	    service: string;
	    storage: string;
	    firstHost: string;
	    lastHost: string;
	    port: number;
	    database: string;
	    user: string;
	    password: string;
	    passwordEnv: string;
	    passFile: string;
	    prod: boolean;
	    sslMode: string;
	    migrationRole: string;
	    confirmation: string;

	    static createFrom(source: any = {}) {
	        return new ClusterRegistration(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.firstHost = source["firstHost"];
	        this.lastHost = source["lastHost"];
	        this.port = source["port"];
	        this.database = source["database"];
	        this.user = source["user"];
	        this.password = source["password"];
	        this.passwordEnv = source["passwordEnv"];
	        this.passFile = source["passFile"];
	        this.prod = source["prod"];
	        this.sslMode = source["sslMode"];
	        this.migrationRole = source["migrationRole"];
	        this.confirmation = source["confirmation"];
	    }
	}
	export class ColumnNode {
	    name: string;
	    type: string;

	    static createFrom(source: any = {}) {
	        return new ColumnNode(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.type = source["type"];
	    }
	}
	export class CommandCompletion {
	    suffixes: string[];
	    replace: number;

	    static createFrom(source: any = {}) {
	        return new CommandCompletion(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.suffixes = source["suffixes"];
	        this.replace = source["replace"];
	    }
	}
	export class CommandCompletionRequest {
	    refresh?: boolean;
	    service: string;
	    storage: string;
	    selector: string;
	    line: string;
	    cursor: number;

	    static createFrom(source: any = {}) {
	        return new CommandCompletionRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.refresh = source["refresh"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.line = source["line"];
	        this.cursor = source["cursor"];
	    }
	}
	export class CompletionCandidate {
	    label: string;
	    insert: string;
	    detail: string;
	    coverage?: string;
	    kind: string;

	    static createFrom(source: any = {}) {
	        return new CompletionCandidate(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.label = source["label"];
	        this.insert = source["insert"];
	        this.detail = source["detail"];
	        this.coverage = source["coverage"];
	        this.kind = source["kind"];
	    }
	}
	export class CompletionRequest {
	    refresh?: boolean;
	    service: string;
	    storage: string;
	    selector: string;
	    sql: string;
	    cursor: number;

	    static createFrom(source: any = {}) {
	        return new CompletionRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.refresh = source["refresh"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.sql = source["sql"];
	        this.cursor = source["cursor"];
	    }
	}
	export class CompletionResponse {
	    replaceStart: number;
	    candidates: CompletionCandidate[];

	    static createFrom(source: any = {}) {
	        return new CompletionResponse(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.replaceStart = source["replaceStart"];
	        this.candidates = this.convertValues(source["candidates"], CompletionCandidate);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class RelationNode {
	    schema: string;
	    name: string;
	    kind: string;
	    coverage?: string;
	    columns?: ColumnNode[];

	    static createFrom(source: any = {}) {
	        return new RelationNode(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schema = source["schema"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.coverage = source["coverage"];
	        this.columns = this.convertValues(source["columns"], ColumnNode);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SchemaNode {
	    name: string;
	    relations: RelationNode[];

	    static createFrom(source: any = {}) {
	        return new SchemaNode(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.relations = this.convertValues(source["relations"], RelationNode);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DatabaseTree {
	    schemas: SchemaNode[];

	    static createFrom(source: any = {}) {
	        return new DatabaseTree(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schemas = this.convertValues(source["schemas"], SchemaNode);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class DiagnoseRequest {
	    refresh?: boolean;
	    service: string;
	    storage: string;
	    selector: string;
	    statements: string[];

	    static createFrom(source: any = {}) {
	        return new DiagnoseRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.refresh = source["refresh"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.statements = source["statements"];
	    }
	}
	export class ExplainRequest {
	    service: string;
	    storage: string;
	    selector: string;
	    sql: string;
	    analyze: boolean;
	    allShards: boolean;
	    confirmation: string;
	    runId: string;

	    static createFrom(source: any = {}) {
	        return new ExplainRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.sql = source["sql"];
	        this.analyze = source["analyze"];
	        this.allShards = source["allShards"];
	        this.confirmation = source["confirmation"];
	        this.runId = source["runId"];
	    }
	}

	export class ForeignKey {
	    name: string;
	    table: string;
	    columns: string[];
	    refTable: string;
	    refColumns: string[];

	    static createFrom(source: any = {}) {
	        return new ForeignKey(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.table = source["table"];
	        this.columns = source["columns"];
	        this.refTable = source["refTable"];
	        this.refColumns = source["refColumns"];
	    }
	}
	export class GuardedCommandRequest {
	    generation?: number;
	    service: string;
	    storage: string;
	    selector: string;
	    command: string;
	    confirmation: string;
	    writeMode: boolean;

	    static createFrom(source: any = {}) {
	        return new GuardedCommandRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.generation = source["generation"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.command = source["command"];
	        this.confirmation = source["confirmation"];
	        this.writeMode = source["writeMode"];
	    }
	}
	export class MigrationApplyRequest {
	    planToken: string;
	    service: string;
	    storage: string;
	    selector: string;
	    name: string;
	    sql: string;
	    canary: boolean;
	    batch: number;
	    resume: boolean;
	    force: boolean;
	    writeMode: boolean;
	    confirmation: string;
	    runId: string;

	    static createFrom(source: any = {}) {
	        return new MigrationApplyRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.planToken = source["planToken"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.name = source["name"];
	        this.sql = source["sql"];
	        this.canary = source["canary"];
	        this.batch = source["batch"];
	        this.resume = source["resume"];
	        this.force = source["force"];
	        this.writeMode = source["writeMode"];
	        this.confirmation = source["confirmation"];
	        this.runId = source["runId"];
	    }
	}
	export class ShardStatus {
	    label: string;
	    database: string;
	    state: string;
	    rows: number;
	    affected: number;
	    durationMs: number;
	    error?: string;
	    sqlState?: string;

	    static createFrom(source: any = {}) {
	        return new ShardStatus(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.label = source["label"];
	        this.database = source["database"];
	        this.state = source["state"];
	        this.rows = source["rows"];
	        this.affected = source["affected"];
	        this.durationMs = source["durationMs"];
	        this.error = source["error"];
	        this.sqlState = source["sqlState"];
	    }
	}
	export class MigrationApplyResponse {
	    name: string;
	    checksum: string;
	    stage: number;
	    stageTotal: number;
	    applied: number;
	    failed: number;
	    skipped: number;
	    remaining: number;
	    completed: boolean;
	    nonAtomic: boolean;
	    durationMs: number;
	    shards: ShardStatus[];
	    pendingShards?: string[];

	    static createFrom(source: any = {}) {
	        return new MigrationApplyResponse(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.checksum = source["checksum"];
	        this.stage = source["stage"];
	        this.stageTotal = source["stageTotal"];
	        this.applied = source["applied"];
	        this.failed = source["failed"];
	        this.skipped = source["skipped"];
	        this.remaining = source["remaining"];
	        this.completed = source["completed"];
	        this.nonAtomic = source["nonAtomic"];
	        this.durationMs = source["durationMs"];
	        this.shards = this.convertValues(source["shards"], ShardStatus);
	        this.pendingShards = source["pendingShards"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class MigrationPreview {
	    text: string;

	    static createFrom(source: any = {}) {
	        return new MigrationPreview(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	    }
	}
	export class MigrationPreviewRequest {
	    service: string;
	    storage: string;
	    selector: string;
	    name: string;
	    sql: string;
	    canary: boolean;
	    batch: number;
	    resume: boolean;
	    force: boolean;

	    static createFrom(source: any = {}) {
	        return new MigrationPreviewRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.name = source["name"];
	        this.sql = source["sql"];
	        this.canary = source["canary"];
	        this.batch = source["batch"];
	        this.resume = source["resume"];
	        this.force = source["force"];
	    }
	}
	export class MigrationStages {
	    prod: boolean;
	    nonTransactional: boolean;
	    confirmation: string;
	    planToken: string;
	    stages: string[][];
	    skipped: string[];
	    applied: string[];
	    changed: boolean;

	    static createFrom(source: any = {}) {
	        return new MigrationStages(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.prod = source["prod"];
	        this.nonTransactional = source["nonTransactional"];
	        this.confirmation = source["confirmation"];
	        this.planToken = source["planToken"];
	        this.stages = source["stages"];
	        this.skipped = source["skipped"];
	        this.applied = source["applied"];
	        this.changed = source["changed"];
	    }
	}
	export class QueryPlan {
	    generation: number;
	    isWrite: boolean;
	    risk: string;
	    refused: boolean;
	    refusal?: string;
	    warnings?: string[];
	    prod: boolean;
	    nonTransactional: boolean;
	    targetCount: number;
	    confirmation?: string;

	    static createFrom(source: any = {}) {
	        return new QueryPlan(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.generation = source["generation"];
	        this.isWrite = source["isWrite"];
	        this.risk = source["risk"];
	        this.refused = source["refused"];
	        this.refusal = source["refusal"];
	        this.warnings = source["warnings"];
	        this.prod = source["prod"];
	        this.nonTransactional = source["nonTransactional"];
	        this.targetCount = source["targetCount"];
	        this.confirmation = source["confirmation"];
	    }
	}
	export class QueryRequest {
	    generation?: number;
	    service: string;
	    storage: string;
	    selector: string;
	    sql: string;
	    writeMode: boolean;
	    confirmation: string;
	    runId: string;

	    static createFrom(source: any = {}) {
	        return new QueryRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.generation = source["generation"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.sql = source["sql"];
	        this.writeMode = source["writeMode"];
	        this.confirmation = source["confirmation"];
	        this.runId = source["runId"];
	    }
	}
	export class QueryResponse {
	    isWrite?: boolean;
	    columnTypes?: string[];
	    arrayInfo?: Record<number, any>;
	    schemaMismatch?: boolean;
	    jsonKinds?: string[];
	    columns: string[];
	    rows: any[][];
	    shards: ShardStatus[];
	    durationMs: number;
	    truncated: boolean;
	    partial: boolean;
	    cancelled: boolean;

	    static createFrom(source: any = {}) {
	        return new QueryResponse(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.isWrite = source["isWrite"];
	        this.columnTypes = source["columnTypes"];
	        this.arrayInfo = source["arrayInfo"];
	        this.schemaMismatch = source["schemaMismatch"];
	        this.jsonKinds = source["jsonKinds"];
	        this.columns = source["columns"];
	        this.rows = source["rows"];
	        this.shards = this.convertValues(source["shards"], ShardStatus);
	        this.durationMs = source["durationMs"];
	        this.truncated = source["truncated"];
	        this.partial = source["partial"];
	        this.cancelled = source["cancelled"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

	export class RuntimeSettings {
	    configPath: string;
	    statementTimeout: string;
	    lockTimeout: string;
	    queryTimeout: string;
	    migrationTimeout: string;
	    maxRows: number;
	    fanoutMode: string;
	    fanoutConcurrency: number;
	    writeErrorMode: string;
	    writeModeDefault: boolean;
	    autoKeymap: boolean;
	    timing: boolean;
	    impact: boolean;
	    suggest: boolean;
	    expanded: boolean;

	    static createFrom(source: any = {}) {
	        return new RuntimeSettings(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.configPath = source["configPath"];
	        this.statementTimeout = source["statementTimeout"];
	        this.lockTimeout = source["lockTimeout"];
	        this.queryTimeout = source["queryTimeout"];
	        this.migrationTimeout = source["migrationTimeout"];
	        this.maxRows = source["maxRows"];
	        this.fanoutMode = source["fanoutMode"];
	        this.fanoutConcurrency = source["fanoutConcurrency"];
	        this.writeErrorMode = source["writeErrorMode"];
	        this.writeModeDefault = source["writeModeDefault"];
	        this.autoKeymap = source["autoKeymap"];
	        this.timing = source["timing"];
	        this.impact = source["impact"];
	        this.suggest = source["suggest"];
	        this.expanded = source["expanded"];
	    }
	}
	export class SavedQuery {
	    name: string;
	    sql: string;

	    static createFrom(source: any = {}) {
	        return new SavedQuery(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.sql = source["sql"];
	    }
	}


	export class SettingsUpdateRequest {
	    configPath: string;
	    statementTimeout: string;
	    lockTimeout: string;
	    queryTimeout: string;
	    migrationTimeout: string;
	    maxRows: number;
	    fanoutMode: string;
	    fanoutConcurrency: number;
	    writeErrorMode: string;
	    writeModeDefault: boolean;
	    autoKeymap: boolean;
	    timing: boolean;
	    impact: boolean;
	    suggest: boolean;
	    expanded: boolean;
	    persist: boolean;

	    static createFrom(source: any = {}) {
	        return new SettingsUpdateRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.configPath = source["configPath"];
	        this.statementTimeout = source["statementTimeout"];
	        this.lockTimeout = source["lockTimeout"];
	        this.queryTimeout = source["queryTimeout"];
	        this.migrationTimeout = source["migrationTimeout"];
	        this.maxRows = source["maxRows"];
	        this.fanoutMode = source["fanoutMode"];
	        this.fanoutConcurrency = source["fanoutConcurrency"];
	        this.writeErrorMode = source["writeErrorMode"];
	        this.writeModeDefault = source["writeModeDefault"];
	        this.autoKeymap = source["autoKeymap"];
	        this.timing = source["timing"];
	        this.impact = source["impact"];
	        this.suggest = source["suggest"];
	        this.expanded = source["expanded"];
	        this.persist = source["persist"];
	    }
	}
	export class SettingsUpdateResponse {
	    settings: RuntimeSettings;
	    backupPath?: string;

	    static createFrom(source: any = {}) {
	        return new SettingsUpdateResponse(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.settings = this.convertValues(source["settings"], RuntimeSettings);
	        this.backupPath = source["backupPath"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ShardDDL {
	    shard: string;
	    ddl: string;
	    error?: string;

	    static createFrom(source: any = {}) {
	        return new ShardDDL(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.shard = source["shard"];
	        this.ddl = source["ddl"];
	        this.error = source["error"];
	    }
	}
	export class ShardHealth {
	    position: number;
	    label: string;
	    ok: boolean;
	    latencyMs: number;
	    error?: string;

	    static createFrom(source: any = {}) {
	        return new ShardHealth(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.position = source["position"];
	        this.label = source["label"];
	        this.ok = source["ok"];
	        this.latencyMs = source["latencyMs"];
	        this.error = source["error"];
	    }
	}
	export class ShardInfo {
	    position: number;
	    label: string;
	    database: string;
	    host: string;
	    port: number;

	    static createFrom(source: any = {}) {
	        return new ShardInfo(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.position = source["position"];
	        this.label = source["label"];
	        this.database = source["database"];
	        this.host = source["host"];
	        this.port = source["port"];
	    }
	}


	export class ToolBlock {
	    kind: string;
	    text?: string;
	    columns?: string[];
	    rows?: string[][];

	    static createFrom(source: any = {}) {
	        return new ToolBlock(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.text = source["text"];
	        this.columns = source["columns"];
	        this.rows = source["rows"];
	    }
	}
	export class ToolRequest {
	    service: string;
	    storage: string;
	    selector: string;
	    command: string;

	    static createFrom(source: any = {}) {
	        return new ToolRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.selector = source["selector"];
	        this.command = source["command"];
	    }
	}
	export class ToolResponse {
	    generation?: number;
	    fileChecksum?: string;
	    text: string;
	    selector?: string;
	    blocks?: ToolBlock[];

	    static createFrom(source: any = {}) {
	        return new ToolResponse(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.generation = source["generation"];
	        this.fileChecksum = source["fileChecksum"];
	        this.text = source["text"];
	        this.selector = source["selector"];
	        this.blocks = this.convertValues(source["blocks"], ToolBlock);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace repl {

	export class GUIPlanFailure {
	    shard: string;
	    error: string;

	    static createFrom(source: any = {}) {
	        return new GUIPlanFailure(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.shard = source["shard"];
	        this.error = source["error"];
	    }
	}
	export class GUIShardTime {
	    shard: string;
	    execMs: number;

	    static createFrom(source: any = {}) {
	        return new GUIShardTime(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.shard = source["shard"];
	        this.execMs = source["execMs"];
	    }
	}
	export class GUIPlanGroup {
	    shape: string;
	    shards: string[];
	    representative: string;
	    times?: GUIShardTime[];
	    planningMs: number;
	    executionMs: number;
	    rowsReturned: number;
	    rowsProcessed: number;
	    diskReadMb: number;
	    tempMb: number;
	    mainProblem: string;
	    risk: string;
	    notEvaluated?: string[];
	    findings: explain.Finding[];
	    tree: explain.PlanNode;
	    planJson: string;

	    static createFrom(source: any = {}) {
	        return new GUIPlanGroup(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.shape = source["shape"];
	        this.shards = source["shards"];
	        this.representative = source["representative"];
	        this.times = this.convertValues(source["times"], GUIShardTime);
	        this.planningMs = source["planningMs"];
	        this.executionMs = source["executionMs"];
	        this.rowsReturned = source["rowsReturned"];
	        this.rowsProcessed = source["rowsProcessed"];
	        this.diskReadMb = source["diskReadMb"];
	        this.tempMb = source["tempMb"];
	        this.mainProblem = source["mainProblem"];
	        this.risk = source["risk"];
	        this.notEvaluated = source["notEvaluated"];
	        this.findings = this.convertValues(source["findings"], explain.Finding);
	        this.tree = this.convertValues(source["tree"], explain.PlanNode);
	        this.planJson = source["planJson"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GUIExplainResult {
	    sql: string;
	    analyzed: boolean;
	    serverVersion: number;
	    shardCount: number;
	    warning?: string;
	    groups: GUIPlanGroup[];
	    failed?: GUIPlanFailure[];

	    static createFrom(source: any = {}) {
	        return new GUIExplainResult(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sql = source["sql"];
	        this.analyzed = source["analyzed"];
	        this.serverVersion = source["serverVersion"];
	        this.shardCount = source["shardCount"];
	        this.warning = source["warning"];
	        this.groups = this.convertValues(source["groups"], GUIPlanGroup);
	        this.failed = this.convertValues(source["failed"], GUIPlanFailure);
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class GUIPlanBaseline {
	    name: string;
	    sql: string;
	    analyzed: boolean;
	    service?: string;
	    storage?: string;
	    target?: string;
	    savedAt?: string;

	    static createFrom(source: any = {}) {
	        return new GUIPlanBaseline(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.sql = source["sql"];
	        this.analyzed = source["analyzed"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.target = source["target"];
	        this.savedAt = source["savedAt"];
	    }
	}
	export class GUIPlanMetrics {
	    analyzed: boolean;
	    cost: number;
	    executionMs: number;
	    planningMs: number;
	    rowsProcessed: number;
	    diskReadMb: number;
	    tempMb: number;
	    findings: number;
	    mainProblem: string;
	    shape: string;

	    static createFrom(source: any = {}) {
	        return new GUIPlanMetrics(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.analyzed = source["analyzed"];
	        this.cost = source["cost"];
	        this.executionMs = source["executionMs"];
	        this.planningMs = source["planningMs"];
	        this.rowsProcessed = source["rowsProcessed"];
	        this.diskReadMb = source["diskReadMb"];
	        this.tempMb = source["tempMb"];
	        this.findings = source["findings"];
	        this.mainProblem = source["mainProblem"];
	        this.shape = source["shape"];
	    }
	}
	export class GUIPlanComparison {
	    baseline: GUIPlanBaseline;
	    sameSql: boolean;
	    before: GUIPlanMetrics;
	    after: GUIPlanMetrics;
	    accessChanges: string[];
	    resolved: string[];
	    introduced: string[];

	    static createFrom(source: any = {}) {
	        return new GUIPlanComparison(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.baseline = this.convertValues(source["baseline"], GUIPlanBaseline);
	        this.sameSql = source["sameSql"];
	        this.before = this.convertValues(source["before"], GUIPlanMetrics);
	        this.after = this.convertValues(source["after"], GUIPlanMetrics);
	        this.accessChanges = source["accessChanges"];
	        this.resolved = source["resolved"];
	        this.introduced = source["introduced"];
	    }

		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}



	export class GUISaveBaselineRequest {
	    name: string;
	    sql: string;
	    planJson: string;
	    service: string;
	    storage: string;
	    target: string;
	    serverVersion: number;
	    overwrite: boolean;

	    static createFrom(source: any = {}) {
	        return new GUISaveBaselineRequest(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.sql = source["sql"];
	        this.planJson = source["planJson"];
	        this.service = source["service"];
	        this.storage = source["storage"];
	        this.target = source["target"];
	        this.serverVersion = source["serverVersion"];
	        this.overwrite = source["overwrite"];
	    }
	}

}

export namespace store {

	export class ShardSet {
	    name: string;
	    selector: string;

	    static createFrom(source: any = {}) {
	        return new ShardSet(source);
	    }

	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.selector = source["selector"];
	    }
	}

}
