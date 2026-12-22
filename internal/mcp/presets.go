package mcp

// Preset is a server that can be added by name. Definition is JSON; $CWD stands for the
// current folder.
type Preset struct {
	Name, Description, About string
	Triggers                 []string
	Definition               string
}

var Presets = []Preset{
	{"duo", "두 CLI가 설계·분담·구현·교차 리뷰",
		"Two-role collaboration with Ollama models or cloud CLIs. duo_plan for design and review, duo_sprint for workspace edits and verification.",
		[]string{"duo", "듀오", "교차 리뷰"},
		`{"builtin":"duo"}`},
	{"code-nav", "프로젝트 코드 탐색 · 정의, 호출 위치, 참조",
		"코드 탐색, 구조, 정의, 호출, 참조. Go AST graph_map, graph_ask (definition), graph_callers; lsp for definitions and references",
		[]string{"코드 탐색", "정의", "호출", "참조", "프로젝트 구조", "caller", "definition", "reference", "symbol", "code-nav"},
		`{"builtin":"code-nav"}`},
	{"rea", "REA 리버스 엔지니어링 (바이너리, Electron/JS, .NET, APK, 웹)",
		"reverse engineering of binaries, Electron/JS apps, .NET, APK, Go, firmware, web pages",
		[]string{"리버스", "역공학", "디컴파일", "디스어셈", "바이너리", "reverse engineer", "decompil", "disassembl", "binary", ".exe", ".dll", ".apk", ".asar", ".elf", ".wasm", "electron", "apk", "reverse-engineer"},
		`{"command":"npx","args":["-y","rea-agents","mcp"],"env":{"REA_MCP_OUTPUT_SCHEMA_PROFILE":"off"}}`},
	{"filesystem", "지정 폴더 파일 읽기/쓰기/검색 (기본: 현재 폴더)",
		"file access in allowed folders",
		nil,
		`{"command":"npx","args":["-y","@modelcontextprotocol/server-filesystem","$CWD"]}`},
	{"memory", "지식 그래프 기반 장기 기억",
		"long-term memory as a knowledge graph",
		[]string{"기억해", "기억나", "remember", "memory"},
		`{"command":"npx","args":["-y","@modelcontextprotocol/server-memory"]}`},
	{"sequential-thinking", "단계별 사고 도구",
		"step-by-step thinking scratchpad",
		[]string{"단계별", "step by step"},
		`{"command":"npx","args":["-y","@modelcontextprotocol/server-sequential-thinking"]}`},
	{"playwright", "브라우저 자동화 (Playwright)",
		"browser automation: open pages, click, fill forms, screenshots",
		[]string{"브라우저", "웹페이지", "웹사이트", "사이트", "browser", "website", "web page", "http://", "https://", "playwright"},
		`{"command":"npx","args":["-y","@playwright/mcp@latest"]}`},
	{"chrome-devtools", "Chrome DevTools 제어/디버깅",
		"control and debug Chrome via DevTools",
		[]string{"크롬", "chrome", "devtools", "콘솔 로그"},
		`{"command":"npx","args":["-y","chrome-devtools-mcp@latest"]}`},
	{"context7", "라이브러리 최신 문서 검색 (Context7)",
		"up-to-date documentation for libraries and frameworks",
		[]string{"문서", "공식 문서", "docs", "documentation", "api reference", "context7"},
		`{"command":"npx","args":["-y","@upstash/context7-mcp"]}`},
	{"everything", "MCP 테스트용 레퍼런스 서버",
		"MCP reference/test server",
		nil,
		`{"command":"npx","args":["-y","@modelcontextprotocol/server-everything"]}`},
}
