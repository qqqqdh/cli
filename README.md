# Ollacode

터미널에서 프로젝트 파일을 읽고 수정하는 코딩 에이전트입니다. Ollama 로컬 모델, Codex, Claude Code, Antigravity 중 하나로 대화하거나 Duo로 두 모델에 구현과 리뷰를 나눠 맡길 수 있습니다.

- **편의 기능**: `/` 명령 메뉴, `@` 파일 첨부, `!` 셸, `#` 메모, 권한 모드, diff 미리보기, 되돌리기, 대화 이어하기
- **이미지 읽기**: 스크린샷·사진·다이어그램·OCR (로컬 비전 모델 자동 선택)
- **MCP 다중 연결**: 내장 Duo 협업 서버, 코드 탐색 서버 `code-nav`, [REA](https://github.com/morluto/rea)를 필요할 때 연결합니다. 프리셋, Claude Code/Codex/agy 설정 가져오기, HTTP/SSE도 지원합니다.
- **스킬**: `SKILL.md` 형식(Claude Code·Codex·agy 공통). 번들 스킬 + 내 스킬 + 다른 에이전트 스킬 폴더 공유
- **🐴 Ponytail**: "게으른 시니어 개발자" 모드 ([DietrichGebert/ponytail](https://github.com/DietrichGebert/ponytail), MIT)

## 설치 및 첫 실행

Git과 Node.js 22.19.0 이상을 준비한 뒤 다음 명령을 실행하세요.

```powershell
# 2.0.19 소스 ZIP을 풀고 package.json이 있는 폴더에서 실행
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

현재 로컬 버전은 `2.0.19`입니다. `ollacode doctor`로 CLI별 설치 상태를 확인할 수 있습니다. 인증과 사용 한도는 조회하지 않습니다.

### 2.0.4–2.0.10 변경 사항

- `ollacode project-check`는 파일 인덱스 개수와 소요 시간, 탐색 제한을 보여줍니다. 최대 15만 항목, 깊이 48까지 확인합니다. 숨김 경로와 의존성 디렉터리는 기본적으로 제외합니다.
- `ollacode mail 팀ID all 메시지`는 실행 중인 워커의 로컬 우편함에 메시지를 보냅니다. all 대신 claude, codex 또는 antigravity를 지정할 수 있습니다. 워커는 400ms마다 확인되는 발신 파일을 사용합니다. 수신 모델이 다음에 우편함을 읽어야 반영됩니다. 메시지는 패치에서 제외됩니다.
- 일반 대화형 편집에서 외부 CLI 세션을 재사용하고 답변을 스트리밍합니다. 도구 호출은 전체 응답을 받은 뒤 기존 권한 검사를 거칩니다. `--one-shot`으로 요청별 실행을 선택합니다. 파이프와 `-p`는 기존 단발 실행 경로를 유지합니다.
- Docker의 Linux 컨테이너를 사용하는 경우 `docker pull node:24-bookworm-slim`으로 이미지를 준비하세요. Git 루트에서 `ollacode isolate check.mjs` 또는 `/team isolated 팀ID check.mjs`를 사용합니다. Git에 추가한 파일의 현재 내용을 읽기 전용으로 복사합니다. 숨김 경로·일부 키 파일·node_modules는 제외합니다. 컨테이너는 일반 사용자로 실행하며 네트워크를 끄고 자원을 제한합니다. 외부 AI 프로세스 자체는 호스트에서 동작합니다. Docker가 없으면 격리 검증은 중단됩니다.
- `ollacode service autostart on`은 현재 폴더의 작업 서버를 사용자 로그인 시 시작하도록 등록합니다. `status`로 등록 위치를 확인하고 `off`로 제거합니다. Windows 시작 폴더, macOS LaunchAgents, Linux 기본 XDG 데스크톱 환경을 지원합니다. 로그인하면 대기 중인 외부 AI 작업이 실행되어 사용량이 발생할 수 있습니다. 기본은 꺼짐입니다. 중단된 편집은 사용자 확인 후 재시도하세요.
- GitHub 자동 설치는 신뢰한 Ed25519 공개키를 ollacode update github 공개키.pem 으로 지정해야 합니다. SHA-256과 패키지 원본 바이트에 대한 Base64 서명(.tgz.sig)을 확인합니다. 기존 미서명 채널은 설치를 보류합니다.

### 2.0.1–2.0.3 변경 사항

- `/live claude 요청`, `/live codex 요청`, `/live antigravity 요청`은 같은 제공자와 모델의 다음 질문에 기존 프로세스를 재사용합니다. 별도의 대화 전용 세션으로 기존 대화와 파일은 전달하지 않습니다. 모델 변경, 취소, 오류, 종료 또는 `/live stop`으로 연결이 종료됩니다. 일반 편집과 팀 작업은 기존 승인 및 도구 경로를 사용합니다.
- `ollacode --restricted`는 기본 대화 에이전트에 프로젝트 내부 파일 도구만 허용합니다. 에이전트의 셸, MCP, 검색을 차단합니다. 사용자가 직접 시작한 명령, 첨부, 벤더 CLI 및 팀 작업에는 적용되지 않습니다. OS 수준 격리는 별도로 구성하세요.
- `/team auto 목표`는 선행 작업자의 보고서와 패치 앞 16,000자를 후속 작업자에게 보냅니다. 작업자 보고서의 @모델 질문은 통합 전에 역할별 최대 1회 교차 검토로 전달됩니다. 큰 패치는 생략될 수 있습니다. 기밀 자료가 있는 폴더에서는 사용하지 마세요.
- `/team verify ID check.mjs`는 통합 폴더의 신뢰하는 JS 검증 파일을 Node 권한 제한으로 실행합니다. 종료 코드 1이면 실패 로그를 Codex에 전달해 최대 두 번 수정을 시도하고 재검사합니다. 네트워크 격리는 보장하지 않습니다. 테스트를 직접 확인한 뒤 허용하세요. 통과하면 통합 리뷰를 다시 요청하며 `/team apply ID` 승인이 필요합니다.
- `ollacode service start`로 프로젝트별 로컬 작업 서버를 시작한 뒤 `ollacode service submit "작업A | 작업B | 작업C"`로 병렬 구현을 맡깁니다. 제출은 세 외부 CLI의 명령과 파일 편집 및 실패 시 다른 모델로 한 번 재시도하는 데 동의하는 동작입니다. 자동 적용은 하지 않습니다. `service status`로 작업 ID와 팀 ID를 구분합니다. `service show 작업ID`, `service send 작업ID 지시`, `service cancel 작업ID`, `service retry 작업ID`, `service stop`을 지원합니다. 지시는 다음 모델 호출에 반영됩니다. 중단 작업의 retry는 새 작업을 만들고 기존 폴더를 보존합니다. 30분 유휴 시 종료하며 재부팅 후 다시 시작하면 대기 작업을 처리합니다. 명령과 결과는 사용자 디렉터리에 평문으로 남습니다.

### 업데이트와 복원

`ollacode update install 경로.tgz SHA256`은 신뢰하는 출처에서 따로 확인한 해시를 사용합니다. npm 의존성 설치가 필요합니다. 설치 스크립트를 끄고 새 사용자 폴더에 설치해 버전과 협업 명령을 확인한 후 전환합니다. `ollacode update status`로 확인하고 `ollacode update rollback`으로 직전 설치본으로 돌아갑니다. 롤백 시 자동 업데이트는 꺼집니다.

자동 업데이트는 기본적으로 꺼져 있습니다. `ollacode update watch 채널.json 공개키.pem`으로 신뢰하는 로컬 배포 폴더와 Ed25519 공개키를 등록하세요. 채널 JSON은 version, sha256, signature 필드를 사용합니다. signature는 같은 디렉터리의 ollama-agent-cli-VERSION.tgz 원본 바이트를 Ed25519로 서명한 Base64 문자열입니다. `ollacode update check` 또는 인수 없는 대화형 시작 시 하루 한 번 더 높은 버전을 확인합니다. `ollacode update off`로 해제합니다. GitHub 채널과 로컬 채널 중 하나만 활성화됩니다.

### 2.0 빠른 시작

`ollacode collab` 또는 `/collab`으로 협업 방식을 비교합니다. 두 모델의 순차 작업은 `/duo`와 Duo MCP가 같은 엔진을 사용합니다. `/trio`는 세 모델의 병렬 검토, `/team`은 세 작업 공간의 구현과 통합을 맡습니다.

- `/team auto 목표`를 입력하면 Claude가 분담안을 제안합니다. 확인 후 독립 작업은 병렬로 실행합니다. 선행 작업이 있으면 성공한 뒤 보고서 일부만 전달합니다. 각 모델은 같은 시작 커밋을 사용하며 다른 작업자의 수정 파일은 통합 시점에 합칩니다.
- `/dashboard`에서 세션 작업과 저장된 팀 및 큐 상태를 확인합니다. 위아래로 선택하고 PgUp과 PgDn으로 출력을 이동합니다. 편집기에서 Ctrl+F로 검색하고 F3으로 다음 결과를 찾습니다. Ctrl+G로 줄을 이동합니다.
- `ollacode queue add "검토 요청"`으로 세 모델 검토를 독립 프로세스에서 실행합니다. 외부 서비스 사용량이 발생합니다. `ollacode queue list`, `show ID`, `cancel ID`, `resume ID`를 사용합니다. 대화형에서는 `/queue`로 시작합니다. 결과는 사용자 폴더의 .ollacode/queue 아래 평문으로 남습니다. 서비스 자동 시작은 제공하지 않습니다. 재개 시 이미 받은 응답은 재사용하며 예산은 새 실행에 다시 적용합니다.
- `/economy on`은 이전 대화의 긴 도구 출력을 줄입니다. 원본 기록은 유지합니다. `ollacode usage cost`는 사용자 설정의 USD/100만 토큰 단가로 추정합니다. 아래 값은 예시입니다.

```json
{
  "pricesUSD": {"codex": {"input": 1, "output": 3, "cached": 0.5}},
  "policies": {"codex": {"shell": false, "mcp": false, "edit": false, "sandboxFiles": ["src/index.js"]}}
}
```

`~/.ollacode/config.json`에서 제공자별로 설정합니다. model, read, edit은 외부 CLI 호출 유형을 제어합니다. read, write, shell, mcp는 Ollacode 에이전트의 도구 호출을 제어합니다. 외부 CLI 자체 편집과 명령을 모두 막으려면 해당 CLI의 edit도 끕니다. 사용자가 직접 입력한 셸 명령에는 적용하지 않습니다.

`ollacode sandbox codex src/index.js "오류 검토"`는 파일 하나를 읽고 별도 모델 작업 폴더에서 제안만 받습니다. 숨김 경로, 링크, 일부 키 파일, 바이너리, 64KiB 초과 파일은 거부합니다. sandboxFiles는 이 명령에만 적용됩니다. 외부 모델 프롬프트에서 흔한 키와 토큰 형식을 가리지만 모든 비밀을 탐지할 수 없습니다. 운영체제 격리와 벤더 자체 도구의 접근 통제를 보장하지 않습니다. 민감한 파일은 보내지 마세요.

`npm run bench`는 임시 Git 저장소와 합성 대화로 측정합니다. OLLACODE_BENCH_FILES와 OLLACODE_SOAK_TURNS로 규모를 조절합니다. 실제 모델의 지연 시간과 비용은 측정하지 않습니다.


처음 여는 폴더에서는 프로젝트 설정, 프로젝트 스킬, AGENTS.md 및 OLLACODE.md 자동 로딩을 기본으로 끕니다. 신뢰할 수 있는 파일인지 검토한 뒤 프로젝트 폴더에서 `ollacode trust allow`를 실행하고 다시 시작합니다. `ollacode trust revoke`로 철회합니다. 설정 파일 내용이 바뀌면 다시 허용해야 합니다. 스킬과 지시 문서의 수정은 신뢰 상태를 바꾸지 않습니다. 벤더 CLI의 자체 설정과 권한은 별도입니다. 도구가 읽을 수 있는 경로를 강제로 격리하지 않습니다.

| 입력 | 사용법 |
| --- | --- |
| `/checkpoint save` | Git 루트에서 추적 파일과 무시되지 않은 미추적 파일을 사용자 폴더에 복사합니다. 민감한 파일도 포함될 수 있습니다. 심볼릭 링크와 하위 저장소가 있으면 중단합니다. |
| `/checkpoint list` · `/checkpoint restore ID` | 복원본을 별도 폴더에 만듭니다. Git 이력, 인덱스, 무시된 파일과 실행 프로세스는 복원하지 않습니다. |
| `/git status` · `/git log` | 현재 상태와 최근 커밋을 확인합니다. `/git stage 파일`과 `/git unstage 파일`은 파일 하나씩 확인 후 처리합니다. |
| `/bg 요청` · `/jobs` · `/jobs 번호` · `/cancel 번호` | 현재 세션에서 세 모델에 읽기 전용 검토를 보냅니다. 종료 시 진행 중인 검토가 취소됩니다. |
| `/auto 요청` | 설계나 긴 요청은 Claude, 테스트는 Antigravity, 구현은 Codex로 제안합니다. 현재 Ollama 모델이 준비된 경우 짧은 설명은 로컬을 제안합니다. 승인하면 기존 대화를 보내지 않고 별도 세션을 저장합니다. |
| `/budget 50000` · `/budget off` | 작업별 예산을 바꿉니다. 시작 옵션은 `--budget 50000`, 설정은 `taskTokenBudget`입니다. 예상 입력과 여유분을 예약하고 80%에서 경고합니다. 도구 내부, 이미 보낸 요청과 서비스별 내부 토큰으로 초과될 수 있습니다. 요금 상한을 보장하지 않습니다. |

### 독립 병렬 구현

작업 내용이 커밋된 깨끗한 Git 루트에서 실행하세요. 미추적 파일과 변경이 남아 있으면 시작하지 않습니다.

```text
/team start README에 사용법 작성 | src/add.js에 덧셈 구현 | test/add.js에 덧셈 테스트 작성
/team list
/team show ID
/team ask ID claude 두 구현에 모순이 있는지 확인해 줘
/team apply ID
```

세 작업을 Claude, Codex, Antigravity 순서로 각각 지정합니다. 승인 후 세 CLI는 동일한 커밋에서 분기한 별도 Worktree에서 파일을 편집하고 명령을 실행할 수 있습니다. 각 작업은 실제 파일 변경이 있어야 합니다. CLI 간 전달되는 보고에 민감한 내용을 포함하지 마세요. Worktree는 파일 변경을 분리하지만 운영체제 샌드박스가 아닙니다.

네 번째 merged 폴더에 순서대로 통합한 후 Codex가 검토합니다. 충돌 시 merged에서 직접 해결하고 git add 후 `/team finish ID`로 나머지 패치를 통합하세요. 수동 검토 상태에서 `/team review ID`로 다시 검토할 수 있습니다. 중단된 역할은 `/team reassign ID claude codex 추가지시`처럼 교체합니다. `/team apply ID`는 패치를 표시하고 확인 후 원래 작업 폴더에 반영합니다. 자동 커밋하지 않습니다. 원본 HEAD가 바뀌거나 변경이 남아 있으면 적용을 거부합니다. 결과와 Worktree는 ~/.ollacode/teams 아래에 남습니다. 보존할 변경을 먼저 확인한 뒤 필요 없는 작업 폴더는 Git의 worktree 관리 기능으로 정리하세요.

### 배포 검증

Go 1.26에서 `go build -o bin/ollacode.exe ./cmd/ollacode-agent-preview`로 직접 빌드할 수 있습니다. Windows 콘솔 입력 처리도 이 경로에 포함됩니다. 버전을 포함한 로컬 빌드는 `go run ./scripts`, 여섯 플랫폼의 npm 설치 파일 생성은 `go run ./scripts pack`으로 실행합니다. 이 과정은 Node 없이 동작합니다. 기존 JS 동작과의 비교 및 실제 npm 설치 검증에는 Node.js 22.19 이상, npm과 Git이 필요합니다. `npm ci`, `npm run verify`, `npm run release:check` 순서로 검증합니다. 마지막 명령은 dist/<플랫폼>-<아키텍처> 아래에 플랫폼별 tarball과 SHA-256 파일을 만들고 새 임시 폴더에 설치해 확인합니다. 패키지는 Windows x64 예시로 `npm install -g ./dist/win32-x64/ollama-agent-cli-2.1.0-alpha.0.tgz`로 설치할 수 있습니다. 개발용 npm link와 같은 명령 이름을 사용합니다. GitHub Actions는 Node 22·24와 세 운영체제에서 검증하도록 구성했으며 2.0.10 태그는 검증 성공 후 정식 릴리스를 만듭니다.

### 터미널 작업 흐름

1. `/plan CSV 가져오기 오류 처리 설계`로 파일을 읽고 구현 순서를 정합니다. 이 요청에서 Ollacode는 모델에 파일 조회 및 검색 도구만 제공합니다. 다음 요청은 원래 권한 모드로 돌아갑니다.
2. 구현을 요청한 뒤 `/diff`에서 N과 P로 변경 구간을 이동합니다. `/edit`에서 Tab으로 파일 경로를 완성합니다.
3. `/review`는 추적 파일의 작업 폴더 변경을, `/review --staged`는 스테이징한 변경을 현재 모델에 전달합니다. `/review src/app.js`로 범위를 제한할 수 있습니다. 외부 모델 사용 시 변경 내용이 해당 서비스에 전달됩니다.
4. `/fork 다른 설계`는 현재 대화를 새 이름으로 복제합니다. 파일은 같은 폴더를 공유합니다. 실행 취소 내역과 도구별 항상 허용 설정은 복사하지 않습니다.
5. `/retry`로 같은 세션에서 실패하거나 중단된 일반 대화, 설계, 검토를 재요청할 수 있습니다. 이전에 실행한 명령이나 편집이 남아 있을 수 있습니다. `/undo`는 마지막 내장 편집 이후 파일 내용이 달라졌다면 복원을 중단합니다.

상세 오류가 필요하면 환경 변수 `OLLACODE_DEBUG=1`로 실행합니다.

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
      "command": "C:/work/cli/bin/ollacode.exe",
      "args": [ "duo-mcp", "--root", "C:/work/my-project"]
    }
  }
}
```

## 입력 & 단축키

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

## 🖼 이미지 읽기

- `@screenshot.png` 또는 `/image`(클립보드)로 첨부하거나, 모델이 `view_image` 도구로 직접 봅니다.
- 현재 모델이 비전 지원이면 이미지를 그대로 전달하고, 아니면 **설치된 비전 모델이 대신 읽어서** 설명을 전달합니다.
- 비전 모델이 없으면 하나 설치하세요: `ollama pull qwen2.5vl:7b` (메모리가 적으면 `gemma3:4b`). 설정 `"visionModel"` 로 고정 가능.
- `/image-reader` 스킬: OCR, 오류 스크린샷, UI 재현, 다이어그램 읽기 지침.

## MCP 서버 관리

**코드 탐색 (`code-nav`)** 은 현재 프로젝트의 소스를 읽는 내장 stdio 서버입니다. 예를 들어 “Decode 함수를 어디서 호출해?”라고 물으면 Go 구문 트리에서 같은 패키지의 직접 호출을 찾을 수 있습니다. `graph_map`은 구조, `graph_ask`는 심볼 정의, `graph_callers`는 호출 위치를 반환합니다. `lsp`는 설치된 언어 서버를 통해 정의·참조·호버를 조회합니다. JS/TS용 언어 서버와 TypeScript는 `npm install`로 함께 설치됩니다. Go의 LSP 조회는 `gopls`를 사용합니다.

도구 실행에 쓰는 `ollacode-core`에 들어 있어 Go를 따로 설치할 필요가 없습니다. `ollacode mcp disable code-nav`로 끄고 `ollacode mcp enable code-nav`로 다시 켤 수 있습니다.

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

## 🐴 Ponytail 모드

`/ponytail` (토글) · `/ponytail lite|full|ultra|off` · `/ponytail default full` (기본값 저장).
켜져 있으면 하단 상태줄에 `🐴 full` 이 표시됩니다.

## 설정

`%USERPROFILE%\.ollacode\config.json` (신뢰한 프로젝트의 `.ollacode/config.json`이 권한 모드를 제외한 설정을 덮어씁니다.)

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

한 라운드는 모델이 보낸 응답 한 번입니다. 한 응답이 도구를 여러 개 호출해도 1라운드로 셉니다. `thinking` 미지원 안내가 나오면 Ollacode가 해당 옵션을 끄고 같은 라운드를 다시 시도합니다.

| 중단 사유 | 이어가는 방법 |
| --- | --- |
| 요청당 한도 도달(기본 30라운드) | 대화창에 `계속`을 입력합니다. 긴 작업을 시작할 때는 `ollacode --max-turns 60`으로 한도를 정할 수 있습니다. 프로젝트 기본값은 `.ollacode/config.json`의 `maxTurns`입니다. |
| 잘못된 도구 호출, 같은 실행 오류 또는 같은 MCP 조회 결과만 3라운드 연속 발생 | 마지막 오류에 나온 인수나 도구 이름을 확인합니다. 파일을 찾지 못하면 모델에 `list_dir`로 경로를 확인하라는 안내가 전달됩니다. 경로를 고쳐 읽기에 성공하면 작업을 이어갑니다. |

`-p`로 실행할 때 위 두 경우의 종료 코드는 `2`입니다. PowerShell에서는 명령 직후 `$LASTEXITCODE`로 확인할 수 있습니다.

## 긴 대화와 도구 출력의 자동 요약

예상 입력이 컨텍스트의 75%에 닿으면 다음 답변을 요청하기 전에 이전 대화를 요약합니다. 도구 설명도 입력 크기에 포함하며, 최근 대화와 현재 질문은 우선 보존합니다. 한 질문에서 도구를 여러 번 썼다면 마지막 호출과 그 결과를 함께 유지합니다.

긴 도구 결과는 처음 사용할 때 요약하고 이후 요청에서 재사용합니다. 기본 기준은 일반 모드 12,000자, 빠른 모드 3,000자이며 작은 컨텍스트에서는 더 낮아집니다. 직접 실행한 `!` 셸 명령도 다음 메시지에 첨부하기 전에 긴 출력을 줄입니다. 요약도 현재 대화에서 선택한 제공자와 모델에 요청하므로 토큰을 사용합니다. 실패하거나 60초가 지나면 원문의 앞뒤와 오류 줄을 중심으로 발췌합니다.

세션 파일에는 대화 및 모델이 호출한 도구의 원문과 요약을 함께 보관합니다. `/resume`은 저장된 요약을 재사용하며, `/status`에서 현재 입력 크기 추정치를 볼 수 있습니다. 특정 주제에 초점을 맞추려면 `/compact [초점]`을 사용하세요.

## ⚡ 저사양 PC에서 빠르게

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
bin/ollacode.exe    Go 실행 파일 (로컬 빌드)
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

## 터미널 개발 명령

프로젝트 폴더에서 `ollacode --provider codex` 등으로 시작합니다. 데스크톱 앱은 필요하지 않습니다.

| 대화창 명령 | 동작 |
| --- | --- |
| `/trio plan 로그인 오류를 검토해 줘` | Claude가 설계, Codex가 구현, Antigravity가 검증을 동시에 검토합니다. |
| `/trio sprint 로그인 오류를 고치고 테스트해 줘` | 세 검토가 모두 성공하면 현재 선택한 모델이 의견을 받아 기존 권한 모드로 구현합니다. |
| `/edit src/app.js` | 터미널에서 UTF-8 파일을 열거나 만듭니다. 방향키, Home/End, PgUp/PgDn, Ctrl+Z, Ctrl+S, Esc를 지원합니다. |
| `/diff [파일]` · `/diff --staged [파일]` | 작업 폴더와 인덱스 또는 인덱스와 HEAD를 비교합니다. 미추적 파일은 이름만 표시합니다. |
| `/usage 20` · `/usage all` | 현재 프로젝트에서 최근 20개 또는 전체 작업의 모델별 입력·출력·캐시 토큰과 소요 시간을 봅니다. |

셸에서도 `ollacode trio "요청"`, `ollacode diff`, `ollacode usage`를 실행할 수 있습니다. Trio는 세 CLI에 요청과 필요한 파일이 전달되며 각각 사용량이 발생합니다. 각 검토는 현재 요청과 프로젝트를 기준으로 합니다. 터미널 편집기는 8 MiB 이하, 줄바꿈 형식이 일정한 파일을 지원합니다. 변경을 저장하기 전에 디스크의 외부 변경을 확인합니다.

사용량은 ~/.ollacode/usage 아래에 프로젝트별로 기록합니다. 프롬프트와 코드 본문은 이 기록에 저장하지 않습니다. 일반 대화, 단발 요청, 직접 실행한 Duo와 Trio, 요약에서 성공한 모델 응답을 집계합니다. 별도 MCP 프로세스의 내부 호출, 실패한 요청의 서비스 청구량은 포함하지 않습니다. 캐시 읽기 집계는 CLI별로 다르며 입력보다 크게 보고될 수 있습니다. 실제 청구량으로 해석하지 마세요.
## 2.0.11–13 터미널 사용법

대화형 화면에서 /model 로 모델을 고르고 /effort 로 추론 수준을 바꿉니다. /team 에서 목표를 입력하려면 첫 커밋이 있는 깨끗한 Git 루트가 필요합니다. /team retry ID 모델 로 실패한 작업을 재시도하고 검토 후 /team apply ID --pick 으로 파일을 선택합니다. /changes 는 최근 편집, /transcript 는 대화 기록입니다. 기본 전용 화면 대신 기존 터미널 스크롤을 쓰려면 OLLACODE_INLINE=1 로 시작하세요.

ollacode setup 과 ollacode doctor --compat 는 설치 버전과 옵션을 점검합니다. 사용량, 로그인은 별도로 확인하세요. 서비스 재시작 시 배정 전 중단은 한 번만 복구합니다. 배정 후 중단은 /team show ID 로 확인하세요.

기본값은 native 입니다. 선택 기능인 OLLACODE_CLI_ISOLATION=docker 는 Docker와 로컬 이미지 ollacode-{codex,claude,antigravity}:local 이 필요합니다. 각 이미지의 PATH에 해당 실행 파일(codex, claude, agy)을 두고 UID 1000으로 /home/agent 에 연결할 ollacode-{제공자}-home 볼륨에 개별 로그인하세요. 모델 전용 호출에는 작업 폴더를 연결하지 않습니다. 읽기와 편집 시 /work 에 각각 읽기 전용과 쓰기 가능으로 연결합니다. 네트워크는 열려 있으며 호스트의 Ollacode 자체 도구에는 적용되지 않습니다. Docker 오류 시 native로 자동 전환하지 않습니다.

## 2.0.14–16 사용 안내

- 입력창 위에는 프로젝트와 모드, 주요 명령이 남습니다. F1 또는 /home 으로 전체 안내를 다시 열고 Esc로 돌아갑니다. Ctrl+O 또는 /logs 로 도구 결과를 펼칩니다. 붙여넣은 블록에 커서가 있으면 블록 원문이 우선합니다.
- /mode 에서 일반, 읽기 전용 설계, 편집, 협업을 선택합니다. 권한 수준은 별도입니다.
- 대화형 시작 시 Ollama 모델 목록과 외부 CLI의 로그인 상태를 백그라운드에서 확인합니다. Codex는 login status, Claude는 auth status, Antigravity는 usage --json을 사용합니다. 제한 모드에서는 외부 CLI를 자동으로 조회하지 않습니다. /model에서 2분 동안 확인 결과를 재사용하며 /accounts로 갱신할 수 있습니다. 로그인 표시는 실제 요청 성공이나 잔여 한도를 보장하지 않습니다.
- / 메뉴는 자주 쓰는 명령 8개를 보여 줍니다. /help 는 전체 목록, /help team 은 병렬 작업 사용법, F1은 현재 상태와 다음 작업을 보여 줍니다.
- 승인창은 y로 한 번 승인, a로 표시된 범위를 이번 세션 동안 승인, n으로 거절 후 지시, d로 전체 보기를 엽니다. 숫자 1~4도 같은 순서입니다. 셸은 같은 명령만, 파일 편집은 세션의 파일 편집 전체를 허용합니다.
- edit_file은 기존 LF 또는 CRLF를 유지합니다. /changes에서는 최근 편집의 상대 경로와 추가·삭제 수를 확인하고 Tab으로 파일을 전환합니다.
- /team → 새 작업 또는 기존 작업 및 복구. 빈 폴더에서만 확인 후 Git과 빈 커밋을 만듭니다. 진행 중 Tab으로 작업자를 선택하고 I로 지시, P로 우선 처리 요청을 보냅니다. 우편함 수신 시점은 모델에 따라 다릅니다.
- 검토 보류 시 사용자가 허용하면 Codex가 최대 두 번 수정하고 다시 검토합니다. 파일 선택에서 일반 텍스트 파일에 변경 구간이 두 개 이상이면 구간별 선택이 가능합니다. 부분 적용 후 테스트를 다시 실행하세요.
- /role claude UI 구현, /window 32000, /budget 100000 등으로 역할·내부 압축 기준·요청 예산을 조정합니다. /profile save 후 다음 실행에서 새 대화 중 /profile load 로 프로젝트 설정을 복원합니다.
- /rewind 는 최근 직접 편집 시점의 대화와 파일을 함께 복원합니다. 작업 중 외부에서 바뀐 파일, 셸, MCP, 팀 작업은 자동 복원하지 않습니다. /checkpoint save 는 별도 Git 파일 백업입니다.
- 새 세션은 프로젝트별 최근 30개를 유지하고 이전 기록은 /archive 에서 읽습니다. 새로 저장한 세션과 입력 기록은 AES-256-GCM으로 암호화합니다. 기존 세션은 일괄 삭제하거나 변환하지 않습니다.
- MCP에는 기본 실행 환경과 명시한 env만 전달합니다. 항상 허용은 동일 조건과 동일 인수에 한합니다. 셸은 256 KiB, 기본 텍스트 읽기는 4 MiB로 제한합니다. 자동 승인 시 셸과 MCP의 파일 접근은 별도 격리가 필요합니다.
- npm ci --omit=optional 로 TypeScript 언어 서버 없는 설치가 가능합니다. npm run check, npm test, npm run test:qa, npm run test:restart, npm run release:check 로 검사합니다.

## 2.0.19 사용 안내

- 처음에는 /start 에서 설계, 편집, 모델 선택, 이어하기, 협업, 실행 권한을 선택하세요. 입력창에 현재 모드와 관련된 명령 두 개를 표시합니다.
- /team 은 시작 전에 Git 상태를 확인합니다. 작업 중인 파일이 있으면 경로를 표시하고 중단합니다. 파일을 자동 보관하거나 커밋하지 않습니다.
- /archive 에서 보관 대화를 확인하고 새 세션으로 이어갈 수 있습니다. 원본 파일 및 셸 상태를 복원하는 기능은 아닙니다.
- /newskill my-review 로 사용자 스킬을 만드세요. 표시된 SKILL.md의 name, description과 본문을 편집한 뒤 /skills reload 를 실행하세요. /my-review src 를 입력하면 본문의 $ARGUMENTS 자리에 src가 들어갑니다. 기존 이름을 덮어쓰지 않습니다.
- graph_ask 는 Go 패키지 변수와 상수도 검색하며 이름이 일치하는 심볼을 먼저 표시합니다.
- 모델이 매번 다른 잘못된 경로를 조회해도 6라운드 연속 진전이 없으면 중단합니다. /logs 에서 원인을 확인하세요.

### 저장 및 실행 범위

Windows는 사용자 계정 DPAPI로 데이터 키를 보호합니다. 다른 운영체제에서는 소유자 전용 키 파일을 사용합니다. ~/.ollacode/vault 와 세션을 함께 보존하세요. 키를 잃거나 Windows 계정이 바뀌면 복호화할 수 없을 수 있습니다. 이전 평문 세션은 다시 저장할 때 변환합니다. 구버전은 새 암호문을 읽을 수 없습니다. 내보낸 파일, 팀 기록, 로그와 체크포인트에는 이 암호화가 적용되지 않습니다.

사용자 설정 파일의 restricted 값을 true로 두면 기본 에이전트에 제한 모드를 계속 적용합니다. 프로젝트 설정에서 해제할 수 없습니다. 셸 바로가기와 MCP 관리도 차단합니다. 외부 CLI와 팀 작업을 포함하는 OS 격리는 별도입니다. Docker 제공자 실행 시 OLLACODE_DOCKER_NETWORK=none 으로 네트워크를 끌 수 있습니다. 온라인 모델 로그인과 요청은 실패할 수 있습니다.

### 대화 중 입력과 스크롤

2.0.20부터 Esc는 진행 중인 대화만 중단하고 남은 예약을 보류합니다. 응답 중 Ctrl+P는 예약을 보류하고 Ctrl+X는 진행 중인 대화와 남은 예약을 모두 취소합니다. /pending에서 수정, 맨 앞으로 이동, 삭제, 재개를 선택합니다. /pending resume, /pending clear, /pending edit 1 새 요청도 지원합니다. 별도의 /queue 작업과는 독립적입니다.

비정상 종료 뒤 /recover로 프로젝트의 요청과 대기열을 확인합니다. 저장한 요청은 마스킹하고 암호화하며 자동 실행하지 않습니다. /resume으로 대화를 먼저 복원하고 변경 파일과 첨부를 확인한 다음 /pending에서 재개하세요. /retry는 중단된 응답의 새 요청을 시작합니다.

기본 대화는 전용 화면에서 열리고 종료하면 기존 터미널로 돌아갑니다. 마우스 입력을 지원하는 터미널에서 휠로 본문을 3줄씩 읽고 End로 최신 내용으로 돌아옵니다. 응답 중에도 스크롤할 수 있으며 입력 기록은 키보드 ↑↓로만 선택합니다. 전용 화면에서 마우스로 텍스트를 선택하려면 터미널에 따라 Shift를 누른 채 드래그하세요.

휠 기록은 이 실행 중 출력된 최근 6,000줄 또는 100만 문자까지 메모리에 보관합니다. 전체 대화는 PgUp 또는 /transcript로 열고 Esc로 돌아옵니다. 터미널 자체 스크롤과 이전 셸 기록을 함께 사용하려면 OLLACODE_INLINE=1로 시작하세요.

일반 대화와 설계 응답 중 하단에 입력할 수 있습니다. Enter는 다음 순서로 예약하고 Tab은 현재 응답을 중단하고 우선 전송합니다. 이미 이루어진 편집은 유지됩니다. Esc는 중단, Ctrl+U는 초안 지우기입니다. 예약은 최대 8건이며 !, #, / 명령은 대기열에 넣지 않습니다. 승인 요청 중에는 승인 메뉴가 우선합니다. 협업 화면의 지시는 기존 팀 기능을 사용하세요.

DeepSeek R1은 별도 설정이 없으면 대화 시작 시 추론을 끕니다. /think on 으로 다시 켤 수 있습니다. 로컬 루프백 Ollama는 웹 프로젝트 관련 질문에서 최상위 HTML, CSS, JS 파일이 8개 이하면 일부를 읽어 첫 요청에 첨부합니다. 자동 첨부를 원치 않으면 사용자 설정에서 autoWebContext 값을 false로 두세요. 모델이 실제 편집 도구를 지원하는지는 /model 에서 확인하세요.

입력 기록은 ~/.ollacode/input-history-v2 에 저장합니다. 기존 history 파일은 그대로 둡니다.
