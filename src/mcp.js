import { duoStageTimeout } from './config.js';
import { serverMeta, matchesTriggers } from './mcpConfig.js';
import { core as sharedCore } from './core.js';

const whole = (n) => { n = Math.floor(Number(n)); return n > 0 ? Math.min(n, 1e9) : 0; };

/**
 * The MCP servers of the user. The Go core starts and stops them, keeps their tool lists
 * and makes the calls; this class mirrors their state so that the screen and the prompt
 * can read it without waiting. A core has one set of servers, so it has one manager.
 *
 * Servers start lazily: when one of their tools is called, when the user's message mentions
 * them (prefetch), or when they are marked `essential: true`.
 * Status: 'idle' (not running) | 'connecting' | 'connected' | 'failed' | 'disabled'.
 */
export class McpManager {
  constructor({ directToolLimit = 20, maxDirectTools = 30, mcpIdleMinutes = 10, duoStageTimeoutMs } = {}, core = sharedCore()) {
    this.core = core;
    this.options = {
      cwd: process.cwd(), // where servers run, as when Node started them
      directToolLimit: whole(directToolLimit), maxDirectTools: whole(maxDirectTools),
      idleMs: mcpIdleMinutes > 0 ? Math.min(mcpIdleMinutes * 60_000, 1e12) : 0,
      duoTimeoutMs: 5 * duoStageTimeout(duoStageTimeoutMs) + 60_000,
    };
    /** @type {Map<string, {config:any, tools:any[], cached:boolean, status:string, error?:string, promise?:Promise<void>}>} */
    this.servers = new Map();
    this.modes = new Map();
    this.changed = new Set(); // names the core has not been told about
    this.child = null; // the core process that knows the servers
    this.onStatus = () => {};
  }

  /** Registers servers without starting them; `essential` ones are connected right away. */
  async registerAll(serverConfigs, onStatus = () => {}) {
    this.onStatus = onStatus;
    const entries = Object.entries(serverConfigs);
    for (const [name, cfg] of entries) this.register(name, cfg);
    // Without a core every use of a server reports the reason.
    if (entries.length) await this.sync().catch(() => {});
    await Promise.all(entries.filter(([, cfg]) => cfg.essential && !cfg.disabled).map(([name]) => this.ensure(name).catch(() => {})));
  }

  register(name, config) {
    this.servers.set(name, { config, tools: [], cached: false, status: config.disabled ? 'disabled' : 'idle' });
    this.modes.delete(name);
    this.changed.add(name);
    this.sync().catch(() => {});
  }

  /** Tells the core about new servers, or about all of them after the core was started again. */
  sync() {
    const next = (this.syncing ?? Promise.resolve()).catch(() => {}).then(async () => {
      await this.core.start();
      if (this.core.child !== this.child) {
        this.child = this.core.child;
        this.core.mcp = this;
        for (const name of this.servers.keys()) this.changed.add(name);
      }
      const names = [...this.changed].filter((name) => this.servers.has(name));
      this.changed.clear();
      if (!names.length) return;
      const servers = Object.fromEntries(names.map((name) => [name, this.servers.get(name).config]));
      try { await this.core.request('mcp.register', { ...this.options, servers }); }
      catch (e) { for (const name of names) this.changed.add(name); throw e; }
    });
    return this.syncing = next;
  }

  /** mcp.status from the core. */
  receive({ servers, modes }) {
    this.modes = new Map(Object.entries(modes));
    for (const { name, status, error, cached, tools } of servers) {
      const entry = this.servers.get(name);
      if (!entry || this.changed.has(name)) continue; // about an older definition
      const before = entry.status;
      const waiting = status === 'idle' && entry.promise; // not started yet
      Object.assign(entry, { status: waiting ? 'connecting' : status, error: error || undefined, cached, tools });
      if (status !== before && (status === 'connected' || status === 'failed')) this.onStatus(name, entry);
    }
  }

  /** The core has ended, and every server with it. */
  lost() {
    this.child = null;
    this.modes.clear();
    for (const s of this.servers.values()) if (s.status === 'connected' || s.status === 'connecting') s.status = 'idle';
  }

  async connect(name, config) {
    this.register(name, config);
    if (config.disabled) return this.onStatus(name, this.servers.get(name));
    await this.ensure(name).catch(() => {});
  }

  /** Starts the server if needed and resolves once it is connected (throws if it fails). */
  ensure(name) {
    const entry = this.servers.get(name);
    if (!entry) return Promise.reject(new Error(`MCP 서버 '${name}'가 설정되어 있지 않습니다.`));
    if (entry.status === 'disabled') return Promise.reject(new Error(`MCP 서버 '${name}'는 비활성화되어 있습니다.`));
    if (entry.promise) return entry.promise;
    if (entry.status !== 'connected') Object.assign(entry, { status: 'connecting', error: undefined });
    return entry.promise = this.sync().then(() => this.core.request('mcp.connect', { name })).then(() => {}, (e) => {
      if (entry.status !== 'failed') { // the core could not even try
        Object.assign(entry, { status: 'failed', error: e.message });
        if (this.servers.get(name) === entry) this.onStatus(name, entry);
      }
      throw e;
    }).finally(() => { entry.promise = undefined; });
  }

  /** Background connect, e.g. when the user's message mentions the server. */
  prefetch(name) {
    this.ensure(name).catch(() => {});
  }

  /** Stops a running server but keeps it registered (and its cached tool list). */
  async stop(name) {
    if (this.servers.get(name)?.status === 'connected') await this.core.request('mcp.stop', { name });
  }

  async disconnect(name) {
    if (!this.servers.delete(name)) return;
    this.modes.delete(name);
    await this.syncing?.catch(() => {});
    if (this.child) await this.core.request('mcp.disconnect', { name }).catch(() => {}); // a lost core has no servers
  }

  connected() {
    return [...this.servers.entries()].filter(([, s]) => s.status === 'connected');
  }

  /** Servers whose tool list is known (running, or cached from an earlier run). */
  known() {
    return [...this.servers.entries()].filter(([, s]) => s.status !== 'disabled' && s.tools.length);
  }

  enabled() {
    return [...this.servers.entries()].filter(([, s]) => s.status !== 'disabled');
  }

  pending() {
    return [...this.servers.entries()].filter(([, s]) => s.status === 'connecting').map(([n]) => n);
  }

  /** Enabled servers whose trigger words appear in the text. */
  relevantTo(text) {
    return this.enabled().filter(([name, s]) => matchesTriggers(text, serverMeta(name, s.config).triggers)).map(([n]) => n);
  }

  modeOf(name) {
    return this.modes.get(name) ?? 'router';
  }

  /** Tools to advertise directly to the model as [{server, tool}]. */
  directTools() {
    const out = [];
    for (const [name, s] of this.connected()) {
      const pinned = new Set(s.config.pinnedTools ?? []);
      const direct = this.modeOf(name) === 'direct';
      for (const tool of s.tools) if (direct || pinned.has(tool.name)) out.push({ server: name, tool });
    }
    return out;
  }

  hasRouterServers() {
    return this.enabled().length > 0;
  }

  /** Accepts "tool", "server/tool" or "mcp__server__tool"; searches running and cached servers. */
  resolve(ref) {
    let server, toolName = String(ref).trim();
    const m = toolName.match(/^mcp__(.+?)__(.+)$/) ?? toolName.match(/^([^/]+)\/(.+)$/);
    if (m) [, server, toolName] = m;
    for (const [name, s] of this.known()) {
      if (server && name !== server) continue;
      const tool = s.tools.find((t) => t.name === toolName);
      if (tool) return { server: name, tool };
    }
    return null;
  }

  search(query, { server, limit = 10 } = {}) {
    const terms = String(query).toLowerCase().split(/[\s,_\-/]+/).filter(Boolean);
    const scored = [];
    for (const [name, s] of this.known()) {
      if (server && name !== server) continue;
      for (const tool of s.tools) {
        const tn = tool.name.toLowerCase();
        const desc = (tool.description ?? '').toLowerCase();
        let score = name.toLowerCase() === terms[0] ? 1 : 0;
        for (const t of terms) {
          if (tn === t) score += 10;
          else if (tn.includes(t)) score += 4;
          if (desc.includes(t)) score += 2;
        }
        if (score > 1) scored.push({ score, server: name, tool });
      }
    }
    scored.sort((a, b) => b.score - a.score);
    return scored.slice(0, limit);
  }

  /** Enabled servers whose tool list has never been seen (they must be started to be searched). */
  uncatalogued() {
    return this.enabled().filter(([, s]) => !s.tools.length).map(([n]) => n);
  }

  /** Asks the core to judge one call. The plan is run with core.finish, which also cancels it. */
  async plan({ server, tool, args, direct = false }, context) {
    await this.sync();
    return this.core.plan('mcp', { server, tool, arguments: args ?? {}, direct }, context);
  }

  /** For callers that already hold permission; the agent plans with its own mode. */
  async call(server, tool, args, signal) {
    const plan = await this.plan({ server, tool, args }, { cwd: process.cwd(), mode: 'auto' });
    if (plan.decision === 'deny') throw new Error(plan.reason);
    return this.core.finish(plan, { signal });
  }

  async closeAll() {
    await this.syncing?.catch(() => {});
    if (!this.child || this.child !== this.core.child) return;
    this.lost();
    await this.core.request('mcp.close', {}, 10_000).catch(() => {});
  }
}
