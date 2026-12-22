import {core} from './core.js';
import { serverMeta } from './mcpConfig.js';

// The Go core decides, previews and runs these. The methods below are for callers that
// already hold permission; the agent goes through core().plan with its own mode.
const own=ctx=>({cwd:ctx.cwd,fast:ctx.fast,mode:'auto'});
const start=async(name,a,ctx)=>{
  const plan=await core().plan(name,a,own(ctx));
  if(plan.decision==='deny')throw Object.assign(Error(plan.reason),plan.code?{code:plan.code}:{});
  return plan;
};
const runs=name=>({
  run:async(a,ctx)=>{const r=await core().finish(await start(name,a,ctx),ctx);return 'isError' in r?r:r.text;},
});
const edits=name=>({
  edits:true,
  plan:async(a,ctx)=>(await start(name,a,ctx)).edit,
  async run(a,ctx){
    const plan=await start(name,a,ctx);
    ctx.beforeWrite?.(plan.edit.path,plan.edit.before);
    return (await core().finish(plan,ctx)).text;
  },
});

/**
 * Built-in tools. `readOnly` tools run without asking for permission.
 * `preview(args)` is the one-line summary shown to the user.
 */
export const builtinTools = [
  {
    name: 'read_file',
    description: 'Read a text file. Returns lines prefixed with line numbers. Use offset/limit for large files.',
    fastDescription: 'Read a file (numbered lines). Use offset/limit.',
    parameters: {
      type: 'object',
      properties: {
        path: { type: 'string', description: 'File path (absolute or relative to the working directory)' },
        offset: { type: 'integer', description: '1-based line to start from' },
        limit: { type: 'integer', description: 'Max lines to read (default 2000)' },
      },
      required: ['path'],
    },
    readOnly: true,
    preview: (a) => a.path,
    ...runs('read_file'),
  },
  {
    name: 'write_file',
    description: 'Create or overwrite a file with the given content. Parent directories are created.',
    fastDescription: 'Create or overwrite a file.',
    parameters: {
      type: 'object',
      properties: {
        path: { type: 'string' },
        content: { type: 'string' },
      },
      required: ['path', 'content'],
    },
    preview: (a) => `${a.path} (${String(a.content ?? '').length} chars)`,
    ...edits('write_file'),
  },
  {
    name: 'edit_file',
    description: 'Replace an exact string in a file. old_string must match exactly and be unique unless replace_all is true.',
    fastDescription: 'Replace exact old_string with new_string in a file.',
    parameters: {
      type: 'object',
      properties: {
        path: { type: 'string' },
        old_string: { type: 'string' },
        new_string: { type: 'string' },
        replace_all: { type: 'boolean' },
      },
      required: ['path', 'old_string', 'new_string'],
    },
    preview: (a) => a.path,
    ...edits('edit_file'),
  },
  {
    name: 'list_dir',
    description: 'List entries of a directory (directories end with /).',
    fastDescription: 'List a directory.',
    parameters: {
      type: 'object',
      properties: { path: { type: 'string', description: 'Directory (default: working directory)' } },
    },
    readOnly: true,
    preview: (a) => a.path ?? '.',
    ...runs('list_dir'),
  },
  {
    name: 'glob',
    description: 'Find files by glob pattern, e.g. "src/**/*.ts".',
    skipInFast: true,
    parameters: {
      type: 'object',
      properties: {
        pattern: { type: 'string' },
        path: { type: 'string', description: 'Base directory (default: working directory)' },
      },
      required: ['pattern'],
    },
    readOnly: true,
    preview: (a) => a.pattern,
    ...runs('glob'),
  },
  {
    name: 'grep',
    description: 'Search file contents with a JavaScript regular expression. Returns file:line: text.',
    fastDescription: 'Regex search in files. Returns file:line: text.',
    parameters: {
      type: 'object',
      properties: {
        pattern: { type: 'string' },
        path: { type: 'string', description: 'File or directory (default: working directory)' },
        ignore_case: { type: 'boolean' },
      },
      required: ['pattern'],
    },
    readOnly: true,
    preview: (a) => `/${a.pattern}/ in ${a.path ?? '.'}`,
    ...runs('grep'),
  },
  {
    name: 'run_shell',
    fastDescription: process.platform === 'win32' ? 'Run a PowerShell command.' : 'Run a bash command.',
    description: process.platform === 'win32'
      ? 'Run a PowerShell command in the working directory and return stdout/stderr.'
      : 'Run a bash command in the working directory and return stdout/stderr.',
    parameters: {
      type: 'object',
      properties: {
        command: { type: 'string' },
        timeout_ms: { type: 'integer', description: 'Default 120000' },
      },
      required: ['command'],
    },
    preview: (a) => a.command,
    ...runs('run_shell'),
  },
];

/** Meta tools that give the model access to large MCP catalogs without advertising every schema. */
export function routerTools(mcp) {
  return [
    {
      name: 'mcp_search_tools',
      fastDescription: 'Search MCP tools by keywords.',
      description:
        'Search the tools of the configured MCP servers (e.g. REA reverse-engineering tools) by keywords. ' +
        'Servers start automatically when needed. Call this first to discover a tool, then mcp_get_tool_schema, then mcp_call_tool.',
      parameters: {
        type: 'object',
        properties: {
          query: { type: 'string', description: 'Keywords, e.g. "electron javascript analyze" or "pe imports"' },
          limit: { type: 'integer', description: 'Max results (default 10)' },
        },
        required: ['query'],
      },
      readOnly: true,
      preview: (a) => a.query,
      async run(a) {
        // A server that has never run has no cached tool list yet: start it if the query is about it
        // (or if nothing else matched), so its tools become searchable.
        const terms = String(a.query).toLowerCase().split(/\s+/).filter(Boolean);
        const unseen = mcp.uncatalogued();
        const about = (n) => `${n} ${serverMeta(n, mcp.servers.get(n).config).about}`.toLowerCase();
        let start = unseen.filter((n) => terms.some((t) => about(n).includes(t)));
        if (!start.length && !mcp.search(a.query).length) start = unseen;
        const failed = [];
        await Promise.all(start.map((n) => mcp.ensure(n).catch((e) => failed.push(e.message))));
        const hits = mcp.search(a.query, { limit: a.limit ?? 10 });
        const notes = [...failed, ...mcp.uncatalogued().map((n) => `(server ${n} not started yet: ${serverMeta(n, mcp.servers.get(n).config).about})`)];
        if (!hits.length) return ['No tools matched. Try other keywords.', ...notes].join('\n');
        return [...hits.map((h) => `${h.server}/${h.tool.name}: ${firstSentence(h.tool.description)}`), ...notes].join('\n');
      },
    },
    {
      name: 'mcp_get_tool_schema',
      description: 'Get the full description and JSON input schema of an MCP tool found with mcp_search_tools.',
      fastDescription: 'Get an MCP tool\'s input schema.',
      parameters: {
        type: 'object',
        properties: { name: { type: 'string', description: 'Tool name, e.g. "rea/analyze_javascript_application"' } },
        required: ['name'],
      },
      readOnly: true,
      preview: (a) => a.name,
      async run(a) {
        const found = mcp.resolve(a.name);
        if (!found) throw new Error(`Unknown tool '${a.name}'. Use mcp_search_tools first.`);
        const { tool } = found;
        return JSON.stringify({ name: `${found.server}/${tool.name}`, description: tool.description, inputSchema: tool.inputSchema }, null, 1);
      },
    },
    {
      name: 'mcp_call_tool',
      description: 'Call an MCP tool with arguments that follow its input schema (from mcp_get_tool_schema).',
      fastDescription: 'Call an MCP tool, e.g. name "rea/inspect_go_binary".',
      parameters: {
        type: 'object',
        properties: {
          name: { type: 'string', description: 'Tool name, e.g. "rea/inspect_pe_imports"' },
          arguments: { type: 'object', description: 'Arguments object matching the tool input schema' },
        },
        required: ['name', 'arguments'],
      },
      // Permission is decided per target tool in the agent.
      preview: (a) => `${a.name} ${JSON.stringify(a.arguments ?? {})}`,
      async run(a, ctx) {
        const found = mcp.resolve(a.name);
        if (!found) throw new Error(`Unknown tool '${a.name}'. Use mcp_search_tools first.`);
        let args = a.arguments ?? {};
        if (typeof args === 'string') args = JSON.parse(args);
        return mcp.call(found.server, found.tool.name, args, ctx.signal);
      },
    },
  ];
}

function firstSentence(s = '') {
  const t = s.replace(/\s+/g, ' ').trim();
  const m = t.match(/^(.{20,200}?[.!?])(\s|$)/);
  return m ? m[1] : t.slice(0, 200);
}
