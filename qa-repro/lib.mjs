// QA 재현 공통 도구. run-all.mjs가 HOME/USERPROFILE을 임시 폴더로 바꾼 자식 프로세스에서 각 사례를 실행합니다.
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

// OLLACODE_TARGET으로 2.0.22 기준판 등 다른 소스 트리를 같은 입력으로 검사합니다.
export const OLLACODE = process.env.OLLACODE_TARGET ? path.resolve(process.env.OLLACODE_TARGET) : path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
export const load = name => import(pathToFileURL(path.join(OLLACODE, 'src', name + '.js')).href);
export const PROJECT = process.cwd();

/** 승인창 호출 횟수를 세는 가짜 UI. answers 배열을 차례로 돌려줍니다. */
export function countingUi(answers = [{ allow: true }]) {
  const ui = { calls: [], async confirm(req) { ui.calls.push(req.label); return answers[Math.min(ui.calls.length - 1, answers.length - 1)]; } };
  return ui;
}

/** 실제 Agent와 McpManager를 만들고 도구 핸들러를 돌려줍니다. */
export async function makeAgent({ ui, mcpServers = {}, permissionMode = 'ask' } = {}) {
  const { DEFAULT_CONFIG } = await load('config');
  const { Agent } = await load('agent');
  const { McpManager } = await load('mcp');
  const { SkillRegistry } = await load('skills');
  const config = { ...structuredClone(DEFAULT_CONFIG), provider: 'ollama', permissionMode, mcpServers, showStats: false };
  const mcp = new McpManager(config);
  await mcp.registerAll(mcpServers);
  const skills = new SkillRegistry({ cwd: PROJECT, externalDirs: [] });
  const agent = new Agent({ cwd: PROJECT, config, skills, mcp, ui, mcpServers: Object.keys(mcpServers) });
  agent.capabilities = ['completion', 'tools'];
  const { handlers } = agent.buildTools();
  return { agent, mcp, handlers, signal: new AbortController().signal };
}

export function report(id, reproduced, evidence) {
  console.log(JSON.stringify({ id, reproduced, evidence }));
}
