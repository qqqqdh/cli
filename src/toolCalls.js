// Keep rejected calls and their feedback in a valid assistant/tool message pair.
export function parseToolCall(raw) {
  const fn = raw?.function;
  const name = typeof fn?.name === 'string' ? fn.name.trim() : '';
  let args = fn?.arguments === undefined ? {} : fn.arguments;
  let error;
  if (typeof args === 'string') {
    try { args = JSON.parse(args); } catch { args = null; }
  }
  if (!args || typeof args !== 'object' || Array.isArray(args)) {
    error = 'Expected a JSON object for function.arguments. Correct the arguments and retry.';
    args = {};
  }
  // Some local providers serialize optional numeric arguments as JSON strings.
  if(name==='read_file'&&!error){
    args={...args};
    for(const k of ['offset','limit']){
      if(args[k]===null||args[k]==='')delete args[k];
      else if(typeof args[k]==='string'&&/^[1-9][0-9]{0,7}$/.test(args[k]))args[k]=Number(args[k]);
    }
  }
  if (!name) error = 'Missing function.name. Choose a named tool; use list_dir({"path":"."}) to inspect the project.';
  return { call: { ...raw, function: { ...fn, name: name || 'invalid_tool_call', arguments: args } }, error };
}

export function toolInputError(name, args, handlers, mcp) {
  const h = handlers.get(name);
  if (!h) return "Unknown tool '" + name + "'. Choose an advertised tool; for project files use list_dir, read_file or write_file.";
  if (h.kind === 'builtin') {
    const schema = h.tool.parameters;
    for (const key of schema?.required ?? []) {
      if (!Object.hasOwn(args, key)) return name + ' requires "' + key + '". Check the advertised parameters.';
    }
    for (const [key, value] of Object.entries(args)) {
      const type = schema?.properties?.[key]?.type;
      if (type === 'integer' ? !Number.isInteger(value) : ['string', 'boolean'].includes(type) && typeof value !== type) {
        return name + '.' + key + ' must be ' + type + '.';
      }
    }
    return;
  }
  if (h.kind !== 'router') return;
  if (name === 'mcp_search_tools') {
    if (typeof args.query !== 'string' || !args.query.trim()) {
      return 'mcp_search_tools requires a nonempty query to search tool descriptions. To inspect a directory, call list_dir({"path":"."}) directly.';
    }
    if (args.limit !== undefined && (!Number.isSafeInteger(args.limit) || args.limit < 1)) return 'limit must be a positive integer.';
    return;
  }
  if (typeof args.name !== 'string' || !args.name.trim()) {
    return name + ' requires the target tool name in "name". For local project files call list_dir, read_file or write_file directly.';
  }
  if (!mcp.resolve(args.name)) return "Unknown MCP target '" + args.name + "'. Choose an exact server/tool name from a keyword search.";
  if (name === 'mcp_call_tool' && args.arguments !== undefined) {
    let nested = args.arguments;
    if (typeof nested === 'string') {
      try { nested = JSON.parse(nested); } catch { nested = null; }
    }
    if (!nested || typeof nested !== 'object' || Array.isArray(nested)) return 'mcp_call_tool.arguments must be a JSON object.';
  }
}
