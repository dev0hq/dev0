export namespace app {
	
	export class ModuleManifest {
	    id: string;
	    label: string;
	    description: string;
	    icon: string;
	    order: number;
	    defaultEnabled: boolean;
	    pinnedBottom?: boolean;
	    keepAlive?: boolean;
	    required?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ModuleManifest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.description = source["description"];
	        this.icon = source["icon"];
	        this.order = source["order"];
	        this.defaultEnabled = source["defaultEnabled"];
	        this.pinnedBottom = source["pinnedBottom"];
	        this.keepAlive = source["keepAlive"];
	        this.required = source["required"];
	    }
	}
	export class BootstrapPayload {
	    version: string;
	    platform: string;
	    goVersion: string;
	    paths: config.Paths;
	    config: config.Config;
	    modules: ModuleManifest[];
	    moduleData: Record<string, any>;
	    services: services.ServiceStatus[];
	    sites: vhosts.Site[];
	    watchers: services.WatcherStatus[];
	    shareTunnels: share.TunnelInfo[];
	    mailpitUnread: number;
	    lastView: string;
	    logs: logs.Entry[];
	
	    static createFrom(source: any = {}) {
	        return new BootstrapPayload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.platform = source["platform"];
	        this.goVersion = source["goVersion"];
	        this.paths = this.convertValues(source["paths"], config.Paths);
	        this.config = this.convertValues(source["config"], config.Config);
	        this.modules = this.convertValues(source["modules"], ModuleManifest);
	        this.moduleData = source["moduleData"];
	        this.services = this.convertValues(source["services"], services.ServiceStatus);
	        this.sites = this.convertValues(source["sites"], vhosts.Site);
	        this.watchers = this.convertValues(source["watchers"], services.WatcherStatus);
	        this.shareTunnels = this.convertValues(source["shareTunnels"], share.TunnelInfo);
	        this.mailpitUnread = source["mailpitUnread"];
	        this.lastView = source["lastView"];
	        this.logs = this.convertValues(source["logs"], logs.Entry);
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
	export class CLICommand {
	    Name: string;
	    Summary: string;
	
	    static createFrom(source: any = {}) {
	        return new CLICommand(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Name = source["Name"];
	        this.Summary = source["Summary"];
	    }
	}
	
	export class WebhookSnapshot {
	    running: boolean;
	    port: number;
	    events: httpclient.WebhookEvent[];
	
	    static createFrom(source: any = {}) {
	        return new WebhookSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.port = source["port"];
	        this.events = this.convertValues(source["events"], httpclient.WebhookEvent);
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

export namespace config {
	
	export class StackProfile {
	    name: string;
	    activePhp?: string;
	    defaultEditor?: string;
	    enabledServices?: string[];
	
	    static createFrom(source: any = {}) {
	        return new StackProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.activePhp = source["activePhp"];
	        this.defaultEditor = source["defaultEditor"];
	        this.enabledServices = source["enabledServices"];
	    }
	}
	export class EditorConfig {
	    id: string;
	    name: string;
	    path: string;
	    args?: string[];
	
	    static createFrom(source: any = {}) {
	        return new EditorConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.args = source["args"];
	    }
	}
	export class Config {
	    theme: string;
	    accentOverride?: string;
	    density: string;
	    fontSize: number;
	    wwwRoots: string[];
	    tld: string;
	    bindAddress: string;
	    runtimeDir: string;
	    backupDir: string;
	    backupRetention: number;
	    backupSchedule?: string;
	    activePhp?: string;
	    defaultEditor?: string;
	    customEditors?: EditorConfig[];
	    profiles?: StackProfile[];
	    launchAtStartup: boolean;
	    startMinimized: boolean;
	    autoStartServices: boolean;
	    autoStartTray: boolean;
	    minimizeToTray: boolean;
	    safeModeDefault: boolean;
	    enabledModules: string[];
	    keybindings?: Record<string, string>;
	    hooks?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new Config(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.theme = source["theme"];
	        this.accentOverride = source["accentOverride"];
	        this.density = source["density"];
	        this.fontSize = source["fontSize"];
	        this.wwwRoots = source["wwwRoots"];
	        this.tld = source["tld"];
	        this.bindAddress = source["bindAddress"];
	        this.runtimeDir = source["runtimeDir"];
	        this.backupDir = source["backupDir"];
	        this.backupRetention = source["backupRetention"];
	        this.backupSchedule = source["backupSchedule"];
	        this.activePhp = source["activePhp"];
	        this.defaultEditor = source["defaultEditor"];
	        this.customEditors = this.convertValues(source["customEditors"], EditorConfig);
	        this.profiles = this.convertValues(source["profiles"], StackProfile);
	        this.launchAtStartup = source["launchAtStartup"];
	        this.startMinimized = source["startMinimized"];
	        this.autoStartServices = source["autoStartServices"];
	        this.autoStartTray = source["autoStartTray"];
	        this.minimizeToTray = source["minimizeToTray"];
	        this.safeModeDefault = source["safeModeDefault"];
	        this.enabledModules = source["enabledModules"];
	        this.keybindings = source["keybindings"];
	        this.hooks = source["hooks"];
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
	
	export class Paths {
	    baseDir: string;
	    configFile: string;
	    database: string;
	    servicesDir: string;
	    logsDir: string;
	    runtimesDir: string;
	    backupsDir: string;
	    certsDir: string;
	
	    static createFrom(source: any = {}) {
	        return new Paths(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.baseDir = source["baseDir"];
	        this.configFile = source["configFile"];
	        this.database = source["database"];
	        this.servicesDir = source["servicesDir"];
	        this.logsDir = source["logsDir"];
	        this.runtimesDir = source["runtimesDir"];
	        this.backupsDir = source["backupsDir"];
	        this.certsDir = source["certsDir"];
	    }
	}
	export class WatcherSpec {
	    name: string;
	    command: string;
	    workDir?: string;
	    autoStart?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new WatcherSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.command = source["command"];
	        this.workDir = source["workDir"];
	        this.autoStart = source["autoStart"];
	    }
	}
	export class ProjectManifest {
	    name?: string;
	    domain?: string;
	    runtime?: string;
	    phpVersion?: string;
	    editor?: string;
	    proxyPort?: number;
	    docRoot?: string;
	    services?: string[];
	    watchers?: WatcherSpec[];
	    logFiles?: string[];
	    env?: Record<string, string>;
	    hooks?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new ProjectManifest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.domain = source["domain"];
	        this.runtime = source["runtime"];
	        this.phpVersion = source["phpVersion"];
	        this.editor = source["editor"];
	        this.proxyPort = source["proxyPort"];
	        this.docRoot = source["docRoot"];
	        this.services = source["services"];
	        this.watchers = this.convertValues(source["watchers"], WatcherSpec);
	        this.logFiles = source["logFiles"];
	        this.env = source["env"];
	        this.hooks = source["hooks"];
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

export namespace db {
	
	export class BackupInfo {
	    name: string;
	    path: string;
	    size: number;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new BackupInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.size = source["size"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class ColumnInfo {
	    name: string;
	    type: string;
	    nullable: boolean;
	    primaryKey: boolean;
	    default?: string;
	
	    static createFrom(source: any = {}) {
	        return new ColumnInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.type = source["type"];
	        this.nullable = source["nullable"];
	        this.primaryKey = source["primaryKey"];
	        this.default = source["default"];
	    }
	}
	export class ForeignKeyEdge {
	    fromTable: string;
	    fromColumn: string;
	    toTable: string;
	    toColumn: string;
	
	    static createFrom(source: any = {}) {
	        return new ForeignKeyEdge(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fromTable = source["fromTable"];
	        this.fromColumn = source["fromColumn"];
	        this.toTable = source["toTable"];
	        this.toColumn = source["toColumn"];
	    }
	}
	export class ERTable {
	    name: string;
	    columns: ColumnInfo[];
	
	    static createFrom(source: any = {}) {
	        return new ERTable(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.columns = this.convertValues(source["columns"], ColumnInfo);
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
	export class ERDiagram {
	    tables: ERTable[];
	    edges: ForeignKeyEdge[];
	    mermaid: string;
	
	    static createFrom(source: any = {}) {
	        return new ERDiagram(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tables = this.convertValues(source["tables"], ERTable);
	        this.edges = this.convertValues(source["edges"], ForeignKeyEdge);
	        this.mermaid = source["mermaid"];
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
	
	
	export class ImportResult {
	    filePath: string;
	    statements: number;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new ImportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.filePath = source["filePath"];
	        this.statements = source["statements"];
	        this.durationMs = source["durationMs"];
	    }
	}
	export class QueryResult {
	    columns: string[];
	    rows: any[][];
	    rowCount: number;
	    affectedRows: number;
	    durationMs: number;
	    executedSql: string;
	    truncated?: boolean;
	    warning?: string;
	
	    static createFrom(source: any = {}) {
	        return new QueryResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.columns = source["columns"];
	        this.rows = source["rows"];
	        this.rowCount = source["rowCount"];
	        this.affectedRows = source["affectedRows"];
	        this.durationMs = source["durationMs"];
	        this.executedSql = source["executedSql"];
	        this.truncated = source["truncated"];
	        this.warning = source["warning"];
	    }
	}
	export class SchemaDiff {
	    missingInTarget: string[];
	    missingInSource: string[];
	    columnDiffs: string[];
	    patchPreview: string;
	
	    static createFrom(source: any = {}) {
	        return new SchemaDiff(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.missingInTarget = source["missingInTarget"];
	        this.missingInSource = source["missingInSource"];
	        this.columnDiffs = source["columnDiffs"];
	        this.patchPreview = source["patchPreview"];
	    }
	}

}

export namespace doctor {
	
	export class Check {
	    id: string;
	    title: string;
	    status: string;
	    summary: string;
	    detail?: string;
	
	    static createFrom(source: any = {}) {
	        return new Check(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.status = source["status"];
	        this.summary = source["summary"];
	        this.detail = source["detail"];
	    }
	}
	export class Report {
	    checks: Check[];
	    logsBytes: number;
	    backupsBytes: number;
	
	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.checks = this.convertValues(source["checks"], Check);
	        this.logsBytes = source["logsBytes"];
	        this.backupsBytes = source["backupsBytes"];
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

export namespace downloader {
	
	export class DetectedBinary {
	    serviceId: string;
	    source: string;
	    path: string;
	    version: string;
	
	    static createFrom(source: any = {}) {
	        return new DetectedBinary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serviceId = source["serviceId"];
	        this.source = source["source"];
	        this.path = source["path"];
	        this.version = source["version"];
	    }
	}
	export class ReleaseAsset {
	    serviceId: string;
	    version: string;
	    url: string;
	    sha256: string;
	    pageUrl: string;
	
	    static createFrom(source: any = {}) {
	        return new ReleaseAsset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.serviceId = source["serviceId"];
	        this.version = source["version"];
	        this.url = source["url"];
	        this.sha256 = source["sha256"];
	        this.pageUrl = source["pageUrl"];
	    }
	}

}

export namespace editors {
	
	export class EditorInfo {
	    id: string;
	    name: string;
	    path: string;
	    args: string[];
	    source: string;
	    found: boolean;
	
	    static createFrom(source: any = {}) {
	        return new EditorInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.args = source["args"];
	        this.source = source["source"];
	        this.found = source["found"];
	    }
	}

}

export namespace githost {
	
	export class DiffFile {
	    path: string;
	    patch: string;
	
	    static createFrom(source: any = {}) {
	        return new DiffFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.patch = source["patch"];
	    }
	}
	export class PullRequest {
	    id: string;
	    number: number;
	    title: string;
	    repo: string;
	    author: string;
	    state: string;
	    draft: boolean;
	    headBranch: string;
	    baseBranch: string;
	    ciStatus: string;
	    webUrl: string;
	    updatedAt: string;
	    accountId: string;
	    provider: string;
	    scope: string;
	
	    static createFrom(source: any = {}) {
	        return new PullRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.number = source["number"];
	        this.title = source["title"];
	        this.repo = source["repo"];
	        this.author = source["author"];
	        this.state = source["state"];
	        this.draft = source["draft"];
	        this.headBranch = source["headBranch"];
	        this.baseBranch = source["baseBranch"];
	        this.ciStatus = source["ciStatus"];
	        this.webUrl = source["webUrl"];
	        this.updatedAt = source["updatedAt"];
	        this.accountId = source["accountId"];
	        this.provider = source["provider"];
	        this.scope = source["scope"];
	    }
	}

}

export namespace gitlocal {
	
	export class Status {
	    isRepo: boolean;
	    branch: string;
	    dirty: number;
	    ahead: number;
	    behind: number;
	    remote: string;
	    summary: string;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.isRepo = source["isRepo"];
	        this.branch = source["branch"];
	        this.dirty = source["dirty"];
	        this.ahead = source["ahead"];
	        this.behind = source["behind"];
	        this.remote = source["remote"];
	        this.summary = source["summary"];
	    }
	}

}

export namespace httpclient {
	
	export class Request {
	    method: string;
	    url: string;
	    headers: Record<string, string>;
	    body: string;
	
	    static createFrom(source: any = {}) {
	        return new Request(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.method = source["method"];
	        this.url = source["url"];
	        this.headers = source["headers"];
	        this.body = source["body"];
	    }
	}
	export class Response {
	    status: number;
	    statusText: string;
	    durationMs: number;
	    headers: Record<string, string>;
	    body: string;
	
	    static createFrom(source: any = {}) {
	        return new Response(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.statusText = source["statusText"];
	        this.durationMs = source["durationMs"];
	        this.headers = source["headers"];
	        this.body = source["body"];
	    }
	}
	export class WebhookEvent {
	    id: string;
	    time: string;
	    method: string;
	    path: string;
	    headers: Record<string, string>;
	    body: string;
	
	    static createFrom(source: any = {}) {
	        return new WebhookEvent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.time = source["time"];
	        this.method = source["method"];
	        this.path = source["path"];
	        this.headers = source["headers"];
	        this.body = source["body"];
	    }
	}

}

export namespace importer {
	
	export class DetectedStack {
	    kind: string;
	    rootDir: string;
	    wwwRoots: string[];
	    services: Record<string, string>;
	    phpVersions: string[];
	    siteCount: number;
	
	    static createFrom(source: any = {}) {
	        return new DetectedStack(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.rootDir = source["rootDir"];
	        this.wwwRoots = source["wwwRoots"];
	        this.services = source["services"];
	        this.phpVersions = source["phpVersions"];
	        this.siteCount = source["siteCount"];
	    }
	}

}

export namespace logs {
	
	export class Entry {
	    id: number;
	    ts: string;
	    source: string;
	    level: string;
	    message: string;
	    raw: string;
	    details?: string;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.ts = source["ts"];
	        this.source = source["source"];
	        this.level = source["level"];
	        this.message = source["message"];
	        this.raw = source["raw"];
	        this.details = source["details"];
	    }
	}

}

export namespace mailpit {
	
	export class Address {
	    Name: string;
	    Address: string;
	
	    static createFrom(source: any = {}) {
	        return new Address(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Name = source["Name"];
	        this.Address = source["Address"];
	    }
	}
	export class MessageDetail {
	    id: string;
	    from: string;
	    to: string;
	    subject: string;
	    created: string;
	    text: string;
	    html: string;
	
	    static createFrom(source: any = {}) {
	        return new MessageDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.from = source["from"];
	        this.to = source["to"];
	        this.subject = source["subject"];
	        this.created = source["created"];
	        this.text = source["text"];
	        this.html = source["html"];
	    }
	}
	export class MessageSummary {
	    id: string;
	    from: string;
	    to: string;
	    subject: string;
	    snippet: string;
	    read: boolean;
	    created: string;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new MessageSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.from = source["from"];
	        this.to = source["to"];
	        this.subject = source["subject"];
	        this.snippet = source["snippet"];
	        this.read = source["read"];
	        this.created = source["created"];
	        this.size = source["size"];
	    }
	}

}

export namespace phpmgr {
	
	export class PHPExtension {
	    name: string;
	    enabled: boolean;
	    lineKind: string;
	    present: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PHPExtension(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.enabled = source["enabled"];
	        this.lineKind = source["lineKind"];
	        this.present = source["present"];
	    }
	}
	export class PHPIniPatch {
	    extensions: Record<string, boolean>;
	    directives: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new PHPIniPatch(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.extensions = source["extensions"];
	        this.directives = source["directives"];
	    }
	}
	export class PHPIniSettings {
	    iniPath: string;
	    extensions: PHPExtension[];
	    directives: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new PHPIniSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.iniPath = source["iniPath"];
	        this.extensions = this.convertValues(source["extensions"], PHPExtension);
	        this.directives = source["directives"];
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
	export class PHPVersion {
	    version: string;
	    dir: string;
	    phpExe: string;
	    cgiExe: string;
	    iniPath: string;
	    source: string;
	    port: number;
	
	    static createFrom(source: any = {}) {
	        return new PHPVersion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.dir = source["dir"];
	        this.phpExe = source["phpExe"];
	        this.cgiExe = source["cgiExe"];
	        this.iniPath = source["iniPath"];
	        this.source = source["source"];
	        this.port = source["port"];
	    }
	}

}

export namespace pty {
	
	export class ExecResult {
	    command: string;
	    workDir: string;
	    output: string;
	    exitCode: number;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new ExecResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.command = source["command"];
	        this.workDir = source["workDir"];
	        this.output = source["output"];
	        this.exitCode = source["exitCode"];
	        this.durationMs = source["durationMs"];
	    }
	}

}

export namespace redisx {
	
	export class KeyDetail {
	    key: string;
	    type: string;
	    ttlMs: number;
	    value: string;
	
	    static createFrom(source: any = {}) {
	        return new KeyDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.type = source["type"];
	        this.ttlMs = source["ttlMs"];
	        this.value = source["value"];
	    }
	}
	export class KeyInfo {
	    key: string;
	    type: string;
	    ttlMs: number;
	
	    static createFrom(source: any = {}) {
	        return new KeyInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.type = source["type"];
	        this.ttlMs = source["ttlMs"];
	    }
	}
	export class ScanResult {
	    keys: KeyInfo[];
	    cursor: number;
	
	    static createFrom(source: any = {}) {
	        return new ScanResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.keys = this.convertValues(source["keys"], KeyInfo);
	        this.cursor = source["cursor"];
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

export namespace scaffold {
	
	export class Request {
	    name: string;
	    template: string;
	    wwwRoot: string;
	    tld: string;
	    phpVersion?: string;
	    editor?: string;
	    createDb?: boolean;
	    dbName?: string;
	    enableTls?: boolean;
	    dbEngine?: string;
	
	    static createFrom(source: any = {}) {
	        return new Request(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.template = source["template"];
	        this.wwwRoot = source["wwwRoot"];
	        this.tld = source["tld"];
	        this.phpVersion = source["phpVersion"];
	        this.editor = source["editor"];
	        this.createDb = source["createDb"];
	        this.dbName = source["dbName"];
	        this.enableTls = source["enableTls"];
	        this.dbEngine = source["dbEngine"];
	    }
	}
	export class Result {
	    name: string;
	    dir: string;
	    domain: string;
	    dbName?: string;
	    notes?: string;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.dir = source["dir"];
	        this.domain = source["domain"];
	        this.dbName = source["dbName"];
	        this.notes = source["notes"];
	    }
	}

}

export namespace services {
	
	export class ServiceStatus {
	    id: string;
	    name: string;
	    category: string;
	    version: string;
	    source: string;
	    binaryPath: string;
	    ports: number[];
	    activePort: number;
	    status: string;
	    pid: number;
	    startedAt?: string;
	    lastError?: string;
	    builtIn: boolean;
	    enabled: boolean;
	    healthProbe?: string;
	    downloadUrl?: string;
	    candidates: downloader.DetectedBinary[];
	
	    static createFrom(source: any = {}) {
	        return new ServiceStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.category = source["category"];
	        this.version = source["version"];
	        this.source = source["source"];
	        this.binaryPath = source["binaryPath"];
	        this.ports = source["ports"];
	        this.activePort = source["activePort"];
	        this.status = source["status"];
	        this.pid = source["pid"];
	        this.startedAt = source["startedAt"];
	        this.lastError = source["lastError"];
	        this.builtIn = source["builtIn"];
	        this.enabled = source["enabled"];
	        this.healthProbe = source["healthProbe"];
	        this.downloadUrl = source["downloadUrl"];
	        this.candidates = this.convertValues(source["candidates"], downloader.DetectedBinary);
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
	export class WatcherStatus {
	    id: string;
	    site: string;
	    name: string;
	    command: string;
	    workDir: string;
	    status: string;
	    pid: number;
	    lastError?: string;
	
	    static createFrom(source: any = {}) {
	        return new WatcherStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.site = source["site"];
	        this.name = source["name"];
	        this.command = source["command"];
	        this.workDir = source["workDir"];
	        this.status = source["status"];
	        this.pid = source["pid"];
	        this.lastError = source["lastError"];
	    }
	}

}

export namespace share {
	
	export class TunnelInfo {
	    site: string;
	    provider: string;
	    localUrl: string;
	    publicUrl: string;
	    pid: number;
	    startedAt: string;
	    status: string;
	    lastError?: string;
	
	    static createFrom(source: any = {}) {
	        return new TunnelInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.site = source["site"];
	        this.provider = source["provider"];
	        this.localUrl = source["localUrl"];
	        this.publicUrl = source["publicUrl"];
	        this.pid = source["pid"];
	        this.startedAt = source["startedAt"];
	        this.status = source["status"];
	        this.lastError = source["lastError"];
	    }
	}

}

export namespace ssh {
	
	export class CommandResult {
	    hostId: string;
	    command: string;
	    output: string;
	    exitCode: number;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new CommandResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hostId = source["hostId"];
	        this.command = source["command"];
	        this.output = source["output"];
	        this.exitCode = source["exitCode"];
	        this.durationMs = source["durationMs"];
	    }
	}
	export class SFTPEntry {
	    name: string;
	    path: string;
	    isDir: boolean;
	    size: number;
	    mode: string;
	    modTime: string;
	
	    static createFrom(source: any = {}) {
	        return new SFTPEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.path = source["path"];
	        this.isDir = source["isDir"];
	        this.size = source["size"];
	        this.mode = source["mode"];
	        this.modTime = source["modTime"];
	    }
	}
	export class TunnelStatus {
	    id: string;
	    hostId: string;
	    localAddr: string;
	    remoteAddr: string;
	    active: boolean;
	    startedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new TunnelStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.hostId = source["hostId"];
	        this.localAddr = source["localAddr"];
	        this.remoteAddr = source["remoteAddr"];
	        this.active = source["active"];
	        this.startedAt = source["startedAt"];
	    }
	}

}

export namespace store {
	
	export class DBConnection {
	    id: string;
	    label: string;
	    engine: string;
	    host: string;
	    port: number;
	    username: string;
	    databaseName: string;
	    filePath: string;
	    secretRef: string;
	    sshHostId: string;
	    env: string;
	    readOnly: boolean;
	    tlsMode: string;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new DBConnection(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.engine = source["engine"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.databaseName = source["databaseName"];
	        this.filePath = source["filePath"];
	        this.secretRef = source["secretRef"];
	        this.sshHostId = source["sshHostId"];
	        this.env = source["env"];
	        this.readOnly = source["readOnly"];
	        this.tlsMode = source["tlsMode"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class GitAccount {
	    id: string;
	    provider: string;
	    label: string;
	    baseUrl: string;
	    secretRef: string;
	    enabled: boolean;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new GitAccount(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.provider = source["provider"];
	        this.label = source["label"];
	        this.baseUrl = source["baseUrl"];
	        this.secretRef = source["secretRef"];
	        this.enabled = source["enabled"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class QueryHistoryEntry {
	    id: number;
	    connectionId: string;
	    statement: string;
	    durationMs: number;
	    executedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new QueryHistoryEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.connectionId = source["connectionId"];
	        this.statement = source["statement"];
	        this.durationMs = source["durationMs"];
	        this.executedAt = source["executedAt"];
	    }
	}
	export class SSHHost {
	    id: string;
	    label: string;
	    host: string;
	    port: number;
	    username: string;
	    authType: string;
	    keyPath: string;
	    secretRef: string;
	    jumpHostId: string;
	    env: string;
	    folder: string;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new SSHHost(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.username = source["username"];
	        this.authType = source["authType"];
	        this.keyPath = source["keyPath"];
	        this.secretRef = source["secretRef"];
	        this.jumpHostId = source["jumpHostId"];
	        this.env = source["env"];
	        this.folder = source["folder"];
	        this.createdAt = source["createdAt"];
	    }
	}
	export class Snippet {
	    id: string;
	    name: string;
	    command: string;
	    category: string;
	    envGuard: string;
	    createdAt: string;
	
	    static createFrom(source: any = {}) {
	        return new Snippet(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.command = source["command"];
	        this.category = source["category"];
	        this.envGuard = source["envGuard"];
	        this.createdAt = source["createdAt"];
	    }
	}

}

export namespace vhosts {
	
	export class Site {
	    id: string;
	    name: string;
	    domain: string;
	    path: string;
	    docRoot: string;
	    runtime: string;
	    proxyPort: number;
	    tlsEnabled: boolean;
	    hasEnv: boolean;
	    git: gitlocal.Status;
	    manifest?: config.ProjectManifest;
	
	    static createFrom(source: any = {}) {
	        return new Site(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.domain = source["domain"];
	        this.path = source["path"];
	        this.docRoot = source["docRoot"];
	        this.runtime = source["runtime"];
	        this.proxyPort = source["proxyPort"];
	        this.tlsEnabled = source["tlsEnabled"];
	        this.hasEnv = source["hasEnv"];
	        this.git = this.convertValues(source["git"], gitlocal.Status);
	        this.manifest = this.convertValues(source["manifest"], config.ProjectManifest);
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
	export class VhostSyncResult {
	    nginxDir: string;
	    apacheFile: string;
	    apacheError?: string;
	    sitesCount: number;
	    validated: boolean;
	    reloaded: boolean;
	    testOutput?: string;
	
	    static createFrom(source: any = {}) {
	        return new VhostSyncResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nginxDir = source["nginxDir"];
	        this.apacheFile = source["apacheFile"];
	        this.apacheError = source["apacheError"];
	        this.sitesCount = source["sitesCount"];
	        this.validated = source["validated"];
	        this.reloaded = source["reloaded"];
	        this.testOutput = source["testOutput"];
	    }
	}

}

