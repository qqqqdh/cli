# Ollacode

터미널에서 프로젝트 파일을 읽고 수정하는 코딩 에이전트입니다. Ollama 로컬 모델, Codex, Claude Code, Antigravity 중 하나로 대화하거나 Duo로 두 모델에 구현과 리뷰를 나눠 맡길 수 있습니다.

- **편의 기능**: `/` 명령 메뉴, `@` 파일 첨부, `!` 셸, `#` 메모, 권한 모드, diff 미리보기, 되돌리기, 대화 이어하기
- **이미지 읽기**: 스크린샷·사진·다이어그램·OCR (로컬 비전 모델 자동 선택)
- **MCP 다중 연결**: 내장 Duo 협업 서버, 코드 탐색 서버 `code-nav`, [REA](https://github.com/morluto/rea)를 필요할 때 연결합니다. 프리셋, Claude Code/Codex/agy 설정 가져오기, HTTP/SSE도 지원합니다.
- **스킬**: `SKILL.md` 형식(Claude Code·Codex·agy 공통). 번들 스킬 + 내 스킬 + 다른 에이전트 스킬 폴더 공유
- **🐴 Ponytail**: "게으른 시니어 개발자" 모드 ([DietrichGebert/ponytail](https://github.com/DietrichGebert/ponytail), MIT)

[설치 및 첫 실행](#설치-및-첫-실행) · [AI 선택과 Duo 협업](#ai-선택과-duo-협업) · [권한과 파일 편집](#권한과-파일-편집) · [MCP 서버 관리](#mcp-서버-관리) · [요청이 중단됐을 때](#요청이-중단됐을-때)

## 편집을 승인하고 한 요청을 되돌리는 과정

승인 모드에서는 모델이 바꾸려는 줄을 먼저 봅니다. 거절 사유는 다음 모델 응답에 전달하고, 승인한 파일은 쓰기 직전의 내용을 요청별로 보관합니다. [승인 및 원본 보관 코드](https://github.com/qqqqdh/cli/blob/805fe9cb67a80b02c075e9ef2308e826582e2ba4/src/agent.js#L571-L616)

| 검색 기본값을 10개에서 20개로 바꾸는 예제 | 디스크에서 확인한 결과 |
| --- | --- |
| 검색 상한 100개까지 20개로 바꾸는 제안을 거절 | 상한 100개 유지 |
| 기본값을 정의한 코드와 도움말 변경을 승인 | 두 파일의 기본값 모두 20개 |
| 같은 요청에서 `/undo`를 한 번 실행 | 두 파일 모두 편집 전 원본과 바이트 단위로 일치 |

이 예제는 모델 응답을 고정해 승인·거절과 실제 파일 복구를 확인한 결과입니다. 별도의 회귀 테스트에서는 텍스트가 같아도 줄바꿈이 CRLF에서 LF로 바뀌면 승인 화면에 삭제 1줄·추가 1줄이 표시되는지 검사합니다. [요청 단위 복구 코드](https://github.com/qqqqdh/cli/blob/805fe9cb67a80b02c075e9ef2308e826582e2ba4/src/agent.js#L638-L650) · [줄바꿈 회귀 테스트](https://github.com/qqqqdh/cli/blob/805fe9cb67a80b02c075e9ef2308e826582e2ba4/test/editor.test.js#L118-L135)

## 설치 및 첫 실행

Git과 Node.js 22.19.0 이상을 준비한 뒤 다음 명령을 실행하세요.

```powershell
git clone https://github.com/qqqqdh/cli.git
cd cli
npm ci
npm link
ollacode --version
```

로컬 모델을 쓰려면 Ollama를 실행한 뒤 `ollama pull llama3.1:8b`로 기본 모델을 한 번 내려받으세요. 작업할 프로젝트 폴더에서 `ollacode "현재 폴더의 파일 목록을 보여줘"`를 실행하면 첫 대화가 열립니다.

Codex를 사용하려면 Codex CLI에 로그인한 뒤 작업할 폴더에서 `ollacode --provider codex`를 실행하세요.

| 하려는 일 | 명령 |
| --- | --- |
| 새 대화 시작 | `ollacode` |
| 마지막 대화 이어가기 / 저장된 대화 선택 | `ollacode -c` / `ollacode --resume` |
| 설치된 Ollama 모델 지정 | `ollacode -m qwen3:14b` |
| 이미지와 함께 질문 | `ollacode -i error.png "이 오류를 설명해줘"` |
| 응답 한 번 받고 종료 | `ollacode -p "이 프로젝트를 설명해줘"` |

### 기존 설치 업데이트

현재 `main`에서는 Duo에 Ollama 모델 두 개를 지정하거나 로컬 모델과 외부 CLI를 함께 쓸 수 있습니다. 한 요청에 사용할 모델 응답 횟수는 `--max-turns`로 조절합니다. 기본값은 30회입니다.

위 방법으로 설치했다면 `main` 브랜치를 체크아웃한 `cli` 폴더에서 실행하세요.

```powershell
git pull --ff-only
npm ci
npm link
ollacode --version
ollacode --help
```

패키지 버전은 `0.4.0`으로 같아도 설치 시점에 따라 지원 기능이 다를 수 있습니다. `--version`은 커밋을 확인할 수 있으면 `0.4.0 (805fe9c)`처럼 표시합니다. `--help`에서 `--max-turns` 옵션을 확인할 수 있습니다.

## AI 선택과 Duo 협업

외부 AI를 쓰려면 해당 CLI(`codex`, `claude`, `agy`)를 설치하고 로그인하세요. 요청과 대화에 포함한 파일 내용은 선택한 서비스로 전송됩니다.

```powershell
ollacode --provider codex
ollacode --provider claude -p "이 함수의 역할을 설명해줘"
ollacode --provider antigravity
```

`/provider`로 AI를 바꾸면 새 대화가 열립니다. `/resume`은 저장된 대화를 해당 AI로 복원합니다. 외부 모델은 `-m <모델명>`으로 지정할 수 있습니다. 기본값은 각 CLI의 모델입니다. 텍스트, 파일 도구, MCP와 자동 요약을 지원하고, 이미지 첨부는 Ollama 모드에서 사용할 수 있습니다.

[Duo의 협업 방식](https://github.com/qqqqdh/duo)을 내장 MCP 도구 두 개로 제공합니다. Ollacode에서 다음처럼 실행하세요.

기본 조합은 Antigravity(설계)와 Codex(리뷰)입니다. 두 CLI에 로그인한 뒤 대화창에서 실행하세요.

```text
/duo plan CSV 가져오기의 오류 처리를 설계하고 담당 파일을 나눠줘
/duo sprint CSV 가져오기에 빈 행 처리를 구현하고 테스트해줘
```

로컬 모델을 포함하려면 역할 옵션을 요청 문장 앞에 둡니다. `ollama list`로 설치된 모델명을 확인하고 아래 예시에서 바꿔 쓰세요.

```text
/duo sprint --architect ollama/gemma3:4b --reviewer ollama/llama3.1:8b 사용 예제와 README를 나눠 작성해줘
/duo sprint --architect ollama/gemma3:4b --reviewer codex CSV 파서와 테스트를 나눠 작성해줘
```

`duo_plan`에서는 설계 담당자가 작업을 나누고 리뷰 담당자가 계획을 검토합니다. `duo_sprint`에서는 두 담당자가 같은 폴더에서 순서대로 구현합니다. 리뷰 담당자가 파일을 변경하면 설계 담당자가 최종 파일을 읽기 전용으로 다시 검토합니다. 이미 요구를 충족한 작업에는 별도 검증 근거가 필요합니다. 중단한 스프린트의 부분 변경은 작업 폴더에 남으므로 Git diff로 확인하세요.

MCP에서도 같은 값을 인수로 전달합니다. 예를 들어 `{"goal":"예제와 README를 나눠 작성해줘","architect":"codex","reviewer":"ollama/gemma3:4b"}`로 호출하면 Codex가 설계를 맡습니다. 클라우드 CLI는 `codex`, `claude`, `antigravity`를 지원하며 `제공자/모델명`으로 모델을 지정할 수 있습니다. Ollama는 `ollama list`에 있는 모델명을 `ollama/` 뒤에 붙이세요. 같은 로컬 모델을 두 역할에 지정하면 역할마다 독립된 요청을 보냅니다.

로컬 역할은 설정된 Ollama 서버의 구조화된 응답으로 작업 폴더를 조회하고 배정된 UTF-8 파일을 생성·수정합니다. 파일당 한도는 32 KiB입니다. 로컬 역할은 셸을 실행하지 않으므로 명령 실행이 필요한 테스트는 실행 권한이 있는 파트너가 맡아야 합니다. 두 역할의 단계별 보고는 서로에게 전달됩니다. 느린 모델은 `.ollacode/config.json`의 `duoStageTimeoutMs`로 단계별 제한을 조정할 수 있습니다. 기본은 5분, 최대는 1시간입니다.

다른 MCP 클라이언트에서는 다음 stdio 설정의 두 경로를 자신의 설치 경로와 작업 폴더로 바꾸세요.

```json
{
  "mcpServers": {
    "duo": {
      "command": "node",
      "args": ["C:/work/cli/bin/ollacode.js", "duo-mcp", "--root", "C:/work/my-project"]
    }
  }
}
```

## 입력과 단축키

| 입력 | 기능 |
| --- | --- |
| `/` | 명령어·스킬 메뉴가 바로 뜸 (입력할수록 필터링, ↑↓ 선택, Tab 완성, Enter 실행) |
| `@경로` | 파일·폴더·이미지 자동완성 후 내용 첨부 |
| `!명령` | 셸 명령을 바로 실행하고 결과를 다음 메시지 맥락에 추가 |
| `#메모` | AGENTS.md(프로젝트) 또는 ~/.ollacode/AGENTS.md(사용자)에 메모 저장 → 매 대화에 반영 |
| `?` | 단축키 패널 |

| 키 | 기능 |
| --- | --- |
| Enter / Alt+Enter·Ctrl+J·줄 끝 `\` | 전송 / 줄바꿈 |
| ↑↓ / Ctrl+R | 입력 기록 / 기록 검색 |
| Ctrl+O | 접힌 붙여넣기의 원문 보기. Esc로 입력창에 돌아옵니다. |
| Ctrl+G | 작성 중인 메시지의 이미지 목록에서 하나를 골라 제거 |
| Shift+Tab | 권한 모드 전환: 매번 확인 → 편집 자동 승인 → 모두 자동(yolo) |
| Esc | 응답 중단, 메뉴 닫기 (Esc 두 번: 입력 지우기) |
| Ctrl+L / Ctrl+C / Ctrl+D | 화면 지우기 / 입력 지우기·두 번이면 종료 / 종료 |
| Ctrl+A·E / Ctrl+U·K / Ctrl+W / Ctrl+←→ | 줄 처음·끝 / 앞·뒤 삭제 / 단어 삭제 / 단어 이동 |

응답 중에 미리 입력한 글자는 다음 프롬프트에 그대로 남습니다. 20초 이상 걸린 작업이 끝나면 알림음이 울립니다.

6줄 이상이거나 1,000자 이상인 붙여넣기는 입력창에서 한 블록으로 표시합니다. 원문 전체가 전송되며, 블록 바로 뒤에서 Backspace를 누르면 블록만 지워집니다.

## 슬래시 명령어

| 명령 | 설명 |
| --- | --- |
| `/help`, `/keys` | 도움말, 단축키 |
| `/clear` | 새 대화 |
| `/compact [초점]` | 대화를 요약해서 컨텍스트 확보 |
| `/resume` | 이전 대화 선택해서 이어하기 (자동 저장됨) |
| `/export [파일]` | 대화를 마크다운으로 저장 |
| `/copy` | 마지막 응답을 클립보드로 복사 |
| `/undo` | 마지막 턴의 파일 변경 되돌리기 |
| `/status` | 모델, 컨텍스트 사용량, 토큰, MCP, 세션 정보 |
| `/image [경로]` | 이미지 첨부 (경로 없으면 클립보드 이미지 — Win+Shift+S 캡처 후 사용) |
| `/attachments` | 첨부 대기 중인 이미지 이름과 폴더를 확인하고 개별 제거 |
| `/model [이름]`, `/models` | 모델 선택 창 / 목록 |
| `/provider [이름]` | 사용할 AI를 선택하고 새 대화 시작 |
| `/duo plan …`, `/duo sprint …` | 두 모델로 계획 검토 / 구현과 리뷰 |
| `/permissions`, `/yolo` | 권한 모드 설정 |
| `/fast [on\|off\|default on\|off]` | ⚡ 빠른 모드 (저사양 PC용) |
| `/mcp …` | MCP 서버 관리 |
| `/skills [검색어\|reload]` | 스킬 목록 |
| `/ponytail [레벨]` | Ponytail 모드 |
| `/memory` | 메모리 파일 열기 |
| `/tools`, `/pin`, `/unpin`, `/think`, `/config`, `/exit` | 기타 |

## 권한과 파일 편집

읽기 전용 도구는 자동 실행됩니다. 그 외에는 화살표 선택 창이 뜹니다:
`1. 예` · `2. 이번 세션 동안 허용` · `3. 아니요, 다르게 하라고 알려주기`.
`write_file`과 `edit_file`의 승인 창에서는 변경 전후의 diff를 보여줍니다. 두 도구로 바꾼 파일은 `/undo`로 되돌릴 수 있습니다. 셸이나 Duo가 수정한 파일은 작업 폴더의 Git diff에서 확인하세요.
승인 창 첫 줄에서 파일명과 추가·삭제 줄 수를 확인하세요. **전체 변경 보기**에서는 방향키와 PgUp/PgDn으로 모든 변경 줄을 읽고 Esc로 같은 승인 창에 돌아옵니다.

## 이미지 읽기

- `@screenshot.png` 또는 `/image`(클립보드)로 첨부하거나, 모델이 `view_image` 도구로 직접 봅니다.
- 현재 모델이 비전 지원이면 이미지를 그대로 전달하고, 아니면 **설치된 비전 모델이 대신 읽어서** 설명을 전달합니다.
- 비전 모델이 없으면 하나 설치하세요: `ollama pull qwen2.5vl:7b` (메모리가 적으면 `gemma3:4b`). 설정 `"visionModel"` 로 고정 가능.
- `/image-reader` 스킬: OCR, 오류 스크린샷, UI 재현, 다이어그램 읽기 지침.

## MCP 서버 관리

**코드 탐색 (`code-nav`)** 은 현재 프로젝트의 소스를 읽는 내장 stdio 서버입니다. 예를 들어 “Decode 함수를 어디서 호출해?”라고 물으면 Go 구문 트리에서 같은 패키지의 직접 호출을 찾을 수 있습니다. `graph_map`은 구조, `graph_ask`는 심볼 정의, `graph_callers`는 호출 위치를 반환합니다. `lsp`는 설치된 언어 서버를 통해 정의·참조·호버를 조회합니다. JS/TS용 언어 서버와 TypeScript는 `npm install`로 함께 설치됩니다. Go의 LSP 조회는 `gopls`를 사용합니다.

Windows x64용 실행 파일을 함께 제공합니다. 다른 플랫폼은 Go 1.25 이상으로 첫 연결 때 포함된 소스를 실행합니다. `ollacode mcp disable code-nav`로 끄고 `ollacode mcp enable code-nav`로 다시 켤 수 있습니다.

```powershell
ollacode mcp                                   # 상태 목록
ollacode mcp presets                           # 프리셋 목록
ollacode mcp add playwright                    # 프리셋 추가
ollacode mcp add fs -- npx -y @modelcontextprotocol/server-filesystem C:/work
ollacode mcp add api --url https://example.com/mcp -H "Authorization: Bearer TOKEN"
ollacode mcp add mytool -s project -e API_KEY=xxx -- node server.js   # 이 프로젝트에만
ollacode mcp import codex                      # claude | codex | agy | all
ollacode mcp disable rea
ollacode mcp enable rea
ollacode mcp get rea
```

대화 중에는 `/mcp …` (즉시 연결/해제, `/mcp reconnect <이름>`). 프리셋에는 `duo`, `code-nav`, `rea`, `filesystem`, `memory`,
`sequential-thinking`, `playwright`, `chrome-devtools`, `context7`, `everything`이 있습니다.
도구가 많은 서버(REA 200개 이상)는 `mcp_search_tools → mcp_get_tool_schema → mcp_call_tool` 라우터로 접근해 컨텍스트를 아낍니다.

## 스킬

`/` 메뉴 또는 `/skills` 로 확인, `/<스킬이름> [인자]` 로 실행. 모델도 `search_skills`/`load_skill` 로 스스로 씁니다.

| 번들 스킬 | 용도 |
| --- | --- |
| `/reverse-engineer` | REA로 바이너리·앱 분석 |
| `/image-reader` | 이미지·스크린샷 읽기, OCR |
| `/commit`, `/code-review`, `/debug`, `/explain-code`, `/write-tests`, `/refactor` | 개발 작업 |
| `/init`, `/doc-writer` | AGENTS.md, 문서 작성 |
| `/mcp-setup`, `/skill-creator` | MCP 설정 도우미, 새 스킬 만들기 |
| `/ponytail-review`, `/ponytail-audit`, `/ponytail-debt`, `/ponytail-gain`, `/ponytail-help` | Ponytail |

스킬 위치: `<프로젝트>/.ollacode/skills`, `~/.ollacode/skills`, 번들 `skills/`, 그리고
`~/.claude/skills`, `~/.codex/skills`, `~/.gemini/skills` (공유 스킬은 두 글자 이상 입력하면 `/` 메뉴에 표시).

## Ponytail 모드

`/ponytail` (토글) · `/ponytail lite|full|ultra|off` · `/ponytail default full` (기본값 저장).
켜져 있으면 하단 상태줄에 `🐴 full` 이 표시됩니다.

## 설정

`%USERPROFILE%\.ollacode\config.json` (프로젝트별: `<프로젝트>\.ollacode\config.json` 이 덮어씀)

```json
{
  "provider": "ollama",
  "model": "llama3.1:8b",
  "maxTurns": 30,
  "visionModel": null,
  "ollamaHost": "http://127.0.0.1:11434",
  "numCtx": 16384,
  "temperature": 0.2,
  "permissionMode": "ask",
  "ponytail": "off",
  "fast": false,
  "fastNumCtx": 8192,
  "fastToolResultChars": 3000,
  "warmup": true,
  "mcpIdleMinutes": 10,
  "skillsInPrompt": "names",
  "notify": true,
  "showThinking": true,
  "directToolLimit": 20,
  "maxDirectTools": 30,
  "maxToolResultChars": 12000,
  "externalSkillDirs": ["~/.claude/skills", "~/.codex/skills", "~/.gemini/skills", "~/.agents/skills"]
}
```

`permissionMode`: `ask` | `acceptEdits` | `auto`. 데이터 위치: `~/.ollacode/` (sessions, history.jsonl, images, AGENTS.md).

## 요청이 중단됐을 때

### 터미널을 닫았거나 대화 저장이 중단된 경우

`ollacode -c`로 최근 대화를 이어가거나 `ollacode --resume`으로 목록에서 대화를 고르세요. 현재 폴더의 대화가 먼저 표시됩니다. 최신 저장 파일이 없거나 손상됐다면 Ollacode가 직전 저장본(`.json.previous`)을 찾아 불러옵니다. 이 경우 마지막으로 저장한 메시지가 빠질 수 있습니다.

대화를 다시 열어도 작업 폴더의 파일은 그대로입니다. 중단 직전의 변경 사항은 `git diff`와 `git status`로 확인하세요.

### 모델이 응답 한도에 도달하거나 도구 호출을 반복한 경우

한 라운드는 모델이 보낸 응답 한 번입니다. 한 응답이 도구를 여러 개 호출해도 1라운드로 셉니다. `thinking` 미지원 안내가 나오면 Ollacode가 해당 옵션을 끄고 같은 라운드를 다시 시도합니다.

| 중단 사유 | 이어가는 방법 |
| --- | --- |
| 요청당 한도 도달(기본 30라운드) | 대화창에 `계속`을 입력합니다. 긴 작업을 시작할 때는 `ollacode --max-turns 60`으로 한도를 정할 수 있습니다. 프로젝트 기본값은 `.ollacode/config.json`의 `maxTurns`입니다. |
| 잘못된 도구 호출, 같은 실행 오류 또는 같은 MCP 조회 결과만 3라운드 연속 발생 | 마지막 오류에 나온 인수나 도구 이름을 확인합니다. 파일을 찾지 못하면 모델에 `list_dir`로 경로를 확인하라는 안내가 전달됩니다. 경로를 고쳐 읽기에 성공하면 작업을 이어갑니다. |

`-p`로 실행할 때 위 두 경우의 종료 코드는 `2`입니다. PowerShell에서는 명령 직후 `$LASTEXITCODE`로 확인할 수 있습니다.

## Duo 협업과 요청 중단 테스트

저장소 루트에서 다음 명령으로 [Duo 역할별 파일 편집과 최종 검토](test/duo-local.test.js), [도구 호출 오류 복구와 반복 중단](test/tool-rounds.test.js)을 확인할 수 있습니다.

```powershell
node --test test/duo-local.test.js test/tool-rounds.test.js
```

## 긴 대화와 도구 출력의 자동 요약

예상 입력이 컨텍스트의 75%에 닿으면 다음 답변을 요청하기 전에 이전 대화를 요약합니다. 도구 설명도 입력 크기에 포함하며, 최근 대화와 현재 질문은 우선 보존합니다. 한 질문에서 도구를 여러 번 썼다면 마지막 호출과 그 결과를 함께 유지합니다.

긴 도구 결과는 처음 사용할 때 요약하고 이후 요청에서 재사용합니다. 기본 기준은 일반 모드 12,000자, 빠른 모드 3,000자이며 작은 컨텍스트에서는 더 낮아집니다. 직접 실행한 `!` 셸 명령도 다음 메시지에 첨부하기 전에 긴 출력을 줄입니다. 요약도 현재 대화에서 선택한 제공자와 모델에 요청하므로 토큰을 사용합니다. 실패하거나 60초가 지나면 원문의 앞뒤와 오류 줄을 중심으로 발췌합니다.

세션 파일에는 대화 및 모델이 호출한 도구의 원문과 요약을 함께 보관합니다. `/resume`은 저장된 요약을 재사용하며, `/status`에서 현재 입력 크기 추정치를 볼 수 있습니다. 특정 주제에 초점을 맞추려면 `/compact [초점]`을 사용하세요.

## 저사양 PC 설정

CPU만 있는 PC에서는 **프롬프트(시스템 프롬프트 + 도구 설명) 처리**가 가장 큰 병목입니다.
ollacode는 이를 줄이기 위해 다음을 자동으로 합니다.

- **미리 데우기**: 시작하자마자(그리고 `/clear`, `/model`, `/compact`, `/resume`, `/fast` 후) 프롬프트를 백그라운드에서
  미리 처리해 둡니다. 하단에 `⏳ 준비 중` → `✓ 준비됨` 으로 표시되고, 그 사이 질문을 입력하면 됩니다.
- **프롬프트 고정**: 세션 동안 시스템 프롬프트와 도구 목록을 고정해서 Ollama의 프롬프트 캐시가 깨지지 않게 합니다.
  MCP가 나중에 연결돼도 프롬프트는 그대로이고, 대화 중 Ponytail·메모(`#`)·스킬 변경은 다음 메시지에 알림으로 붙습니다.

- **필요할 때만 불러오기 (지연 로딩)**:
  - MCP 서버는 시작할 때 띄우지 않고, 도구가 처음 호출될 때 연결합니다. 한 번 연결하면 도구 목록을
    `~/.ollacode/mcp-cache/` 에 저장해서 다음부터는 서버를 띄우지 않고도 검색할 수 있습니다.
  - 메시지에 서버 관련 단어(예: REA → `.exe`, `apk`, `리버스`, `디컴파일`)가 있으면 백그라운드로 미리 연결하고,
    모델에게 해당 서버를 쓰라는 힌트를 그 메시지에만 붙입니다.
  - 10분(`mcpIdleMinutes`) 동안 안 쓴 서버는 종료해서 메모리를 돌려받습니다. 필요하면 다시 자동 연결됩니다.
  - 꼭 필요한 서버만 `/mcp essential <이름>` 으로 시작할 때부터 연결합니다. 수동 제어: `/mcp connect|stop <이름>`.
  - 스킬은 프롬프트에 **이름만** 넣고(`skillsInPrompt: "names"`), 메시지에 "커밋해줘", "리뷰해줘" 같은 트리거 문구가 있으면
    해당 스킬을 쓰라는 힌트를 붙입니다. 내용은 `load_skill` 로 그때 불러옵니다.

**빠른 모드** (`/fast`, `ollacode --fast`, 기본값으로: `/fast default on`)

| | 일반 | 빠른 모드 |
| --- | --- | --- |
| 시스템 프롬프트 | 스킬 목록·상세 규칙 포함 | 핵심만 (스킬은 `load_skill` 로 찾아 씀) |
| 도구 | 전체 + MCP 직접 노출 | read/write/edit/list/grep/shell/load_skill + MCP 라우터, 설명 축약 |
| 컨텍스트 (`num_ctx`) | 16384 | 8192 (`fastNumCtx`) |
| 도구 결과 최대 | 12000자 | 3000자 (`fastToolResultChars`) |
| `read_file` 기본 | 2000줄 | 250줄 |
| thinking | 설정대로 | 지원 모델이면 끔 |

`/status` 에서 미리 처리 상태와 마지막 요청의 프롬프트 처리 시간을 볼 수 있고, 응답 끝에도
`프롬프트 1,746 tok 1.1s` 처럼 표시됩니다.

Ollama 쪽 권장 설정 (사용자 환경변수 → Ollama 재시작):

```powershell
setx OLLAMA_FLASH_ATTENTION 1
setx OLLAMA_KV_CACHE_TYPE q8_0
```

그리고 가장 효과가 큰 것은 **작은 모델**입니다: `ollama pull qwen3:4b` (균형) / `qwen3:1.7b` (아주 빠름).

## 모델 선택 팁

도구 호출 지원 모델이 필요합니다(`/model` 에 `tools` 표시). 8B 모델은 엉뚱한 도구를 부르거나 스킬 지침을 끝까지
따르지 못하는 경우가 많습니다. `qwen3:14b`, `qwen3-coder:30b`, `gpt-oss:20b` 이상을 권장합니다.

## 구조

```
bin/ollacode.js     진입점
src/index.js        인자/하위명령, 시작 화면
src/repl.js         대화 루프, 슬래시 명령, 자동완성, 권한 창
src/editor.js       라인 에디터 (실시간 메뉴, 한글 폭, 붙여넣기, 선택 창)
src/agent.js        에이전트 루프, 시스템 프롬프트, 권한, 되돌리기, 요약
src/markdown.js     스트리밍 마크다운 렌더링
src/diff.js         편집 diff
src/sessions.js     대화 저장/이어하기/내보내기
src/files.js        @ 파일 인덱스와 첨부
src/images.js       비전 모델 선택, 이미지 설명, 클립보드 이미지
src/ollama.js       Ollama 클라이언트
src/providers.js    Codex, Claude Code, Antigravity CLI 연결
src/duo.js, duoRoles.js, duoLocal.js   Duo MCP 단계 실행, 역할 선택, 로컬 모델 작업
src/toolCalls.js    도구 호출 이름과 인수 검증
src/mcp.js, mcpConfig.js, mcpCommands.js   MCP 연결/설정/명령
src/skills.js       스킬 탐색/로드
src/tools.js        내장 도구
skills/             번들 스킬 (ponytail* 은 MIT, skills/ponytail/LICENSE)
```
