# Go 이전 5단계 · 대화형 명령 39개

[Git 비교 단계](stage5-diff.md) 다음으로 `cmd/ollacode-agent-preview`에 나머지 39개 명령의 실행 경로를 연결했다. 기본 72개 모두 Go에서 호출할 수 있다. 미리보기 전용 `/sessions`는 별도다. JS 제품·npm 실행기·데스크톱은 이번 변경에 포함하지 않는다.

## 실행

저장소 루트에서 로컬에 설치한 Ollama 모델 이름을 지정한다.

```powershell
go build -o dist/ollacode-agent-preview.exe ./cmd/ollacode-agent-preview
./dist/ollacode-agent-preview.exe --chat --model llama3.1:8b
```

### 대화창 없이 실행

Go 미리보기는 `src/index.js`의 독립 명령을 아래처럼 받는다. `-h`와 `--help`는 표준 출력에 도움말을 쓴다. `-v`와 `--version`은 빌드 버전을 출력한다. 릴리스 빌드에는 `-ldflags "-X main.version=버전"`을 사용한다.

| 명령 | 동작과 주의 사항 |
| --- | --- |
| `project-check` | 링크와 빌드 폴더를 건너뛰고 파일·폴더 수, 상위 확장자 10개를 JSON으로 출력한다. 깊이 48, 총 15만 항목을 넘거나 일부 폴더를 읽지 못하면 truncated가 true이며 종료 코드는 2다. |
| `study` | 오프라인 설문 7개를 완료하면 현재 폴더에 study-UUID.json을 새로 만든다. |
| `collab`, `skills [검색어]` | 협업 명령 안내와 스킬 목록을 표시한다. 기본 스킬은 실행 파일 옆 skills 또는 bin·dist의 상위 폴더에 있는 skills에서 찾는다. |
| `trust [status\|allow\|revoke]` | 현재 프로젝트 설정의 신뢰 여부를 조회하거나 바꾼다. 프로젝트 설정 내용이 바뀌면 다시 확인해야 한다. |
| `diff [--staged] [파일]`, `checkpoint [list\|save\|restore ID]` | Git 비교와 별도 사본 저장·복구를 수행한다. 저장할 때 무시되지 않은 미추적 파일을 포함한다. 복구는 원본을 덮어쓰지 않는다. |
| `mail 팀ID 수신자 메시지` | 현재 프로젝트에서 진행 중인 팀에만 메시지를 넣는다. |
| `usage [개수\|all\|cost\|audit]` | JS와 공유하는 프로젝트 사용량을 읽는다. 대화와 단일 요청의 --usage 기록은 기존처럼 미리보기 전용 경로에 따로 쓴다. |
| `sandbox 제공자 파일 요청`, `trio 요청` | 즉시 외부 호출한다. sandbox는 민감 경로를 거부하고 최대 64 KiB 텍스트를 마스킹해 전달한다. trio는 세 CLI에 프로젝트 읽기 권한을 준다. 독립 명령은 편집하지 않는다. |
| `isolate 파일.js` | 추적 파일을 Docker에서 검증한다. Docker 실행 실패 시 호스트에서 실행하지 않는다. |
| `service`, `queue` | 인수 생략 시 각각 status와 list를 실행한다. 실제 작업 시작·제출 시 외부 모델이나 편집이 실행될 수 있다. service-worker, service-login, queue-worker도 같은 바이너리를 사용한다. |
| `mcp help`, `duo-mcp [--root 폴더]` | MCP 설정 명령과 Duo 표준 입출력 서버를 지원한다. 가져온 서버는 비활성으로 저장하며 get은 자격 증명을 제외한 요약을 표시한다. 연결 관리는 대화창에서 실행한다. |
| `update status`, `update check --base-version 정식버전` | npm 채널을 읽고 서명과 버전을 확인한다. 미리보기에서 설치본과 채널 설정을 변경하지 않는다. 설치·롤백은 6단계 대상이다. |

`-p`와 `--print`를 생략하면 대화 모드 외에서 파이프 또는 파일로 들어온 표준 입력을 최대 8 MiB까지 읽는다. 로컬 요청에는 `--model`이 필요하다. 이미지 옵션 `-i`는 `--image`와 같다.

`doctor`는 설치 경로와 버전을 표시한다. `setup`과 `doctor --compat`는 외부 CLI 3종의 필수 옵션을 확인하고 호환 기록을 갱신한다. 하나라도 실패하면 종료 코드는 1이다. 이 검사에는 모델 호출이 없다.

```powershell
./dist/ollacode-agent-preview.exe doctor --compat
./dist/ollacode-agent-preview.exe --provider codex -p "17 더하기 25는?" --usage --budget 2000
```

`--provider codex|claude|antigravity`와 `-p` 또는 `--print`를 함께 지정하면 해당 CLI 계정으로 즉시 한 번 요청한다. 별도 승인 창 없이 사용량이 발생한다. 프로젝트 대신 제공자별 전용 폴더에서 모델 전용 권한으로 실행하며 파일 첨부, 도구, 대화 모드를 지원하지 않는다. `--model` 또는 `-m`을 생략하면 저장된 제공자 모델과 추론 수준을 사용하고, 모델 설정이 없으면 CLI 기본값을 따른다. 모델을 바꾸면 저장된 추론 수준은 이번 요청에서 제외한다. 예산 설정이 있으면 `--usage`가 필요하다. 예산은 호출 전 예상치로 검사하며 실제 청구액 상한을 보장하지 않는다.

기본 대화 기록은 메모리에 둔다. 대화를 암호화해 보관하려면 `--save`, 토큰을 집계하려면 `--usage`를 추가한다. `/export`, 체크포인트, 대기열, 프로필, 스킬과 MCP 설정은 명령 실행 시 별도로 디스크에 기록한다. 평문 파일에 민감한 내용이 포함될 수 있다. `/mcp` 입력은 입력 기록에 넣지 않는다.

## 명령별 사용법

| 명령 | 동작 |
| --- | --- |
| `/profile save`, `/profile show`, `/profile load` | 프로젝트별 작업 모델·역할·예산·문맥 한도. 예산이 있으면 복원할 때도 --usage가 필요하다. |
| `/role claude 설계 검토` | 협업 역할 지정. off로 해제한다. |
| `/mode` | 일반·설계·편집·협업 선택. 설계 대화에는 읽기 도구만 제공한다. 협업은 세 CLI의 검토를 받는다. |
| `/permissions`, `/yolo` | ask·acceptEdits·auto 전환. 자동 승인은 시작 시 --edit로 지정한 파일에만 적용한다. MCP는 별도 확인한다. |
| `/fast [on\|off]`, `/ponytail [lite\|full\|ultra\|off]` | 짧은 지침과 도구 결과 한도, 간결한 구현 지침. default 뒤의 값을 사용자 설정에 저장할 수 있다. |
| `/provider`, `/effort medium` | 새 대화에서 Ollama·Codex·Claude·Antigravity 선택. 외부 제공자는 이후 대화와 도구 결과를 받는다. 기존 기록 복구는 Ollama에서 진행한다. |
| `/accounts`, `/doctor`, `/setup` | 로그인 상태와 실행 환경을 진단한다. /doctor는 Node·Git·Ollama·Docker와 외부 CLI 버전을 점검한다. /setup 또는 /doctor --compat는 필수 옵션을 확인하고 호환되는 버전을 격리 모드별로 기록해 변경을 표시한다. 설치나 로그인은 수행하지 않는다. |
| `/plan 요청`, `/review [--staged] [파일]` | 읽기 전용 설계와 변경 검토. Git 변경은 전송 전에 확인한다. |
| `/git status`, `/git log`, `/git stage 파일`, `/git unstage 파일` | 상태·기록 조회와 파일 하나의 인덱스 변경. |
| `/checkpoint save`, `/checkpoint list`, `/checkpoint restore ID` | Git 루트에서 추적 파일과 무시되지 않은 미추적 파일을 백업한다. 복원은 recovered 아래 새 폴더로 한다. |
| `/edit 파일`, `/memory [project\|user]` | EDITOR 실행 파일 또는 Windows 메모장, Unix vi에서 임시 사본 편집. 편집기를 종료하면 저장 전에 변경을 확인한다. 메모리는 AGENTS.md를 사용한다. |
| `/rewind` | 최근 모델 편집과 해당 요청 이후 대화 복원. 외부에서 파일이 변경되면 중단한다. |
| `/export [이름.md]`, `/copy` | 새 Markdown 파일로 내보내기, 마지막 답변을 시스템 클립보드로 복사. |
| `/skills [검색어\|reload]`, `/newskill 이름` | 스킬 검색·다시 읽기·사용자 템플릿 생성. |
| `/mcp help`, `/pin 서버/도구`, `/unpin 서버/도구` | 서버 등록·가져오기·연결·중지와 직접 노출. 예를 들어 /mcp connect code-nav 후 /pin code-nav/graph_ask를 실행한다. fast·설계 모드에서는 고정 도구를 제외한다. |
| `/auto 요청` | 요청 유형에 따라 로컬 모델 또는 외부 CLI를 선택한 뒤 별도로 읽기 전용 실행한다. |
| `/live claude 요청`, `/live stop` | 현재 대화와 분리된 외부 CLI 연속 세션 시작·종료. |
| `/sandbox codex 파일 요청` | 최대 64 KiB UTF-8 파일을 확인하고 마스킹한 뒤 전송한다. |
| `/collab`, `/duo plan 요청`, `/trio plan 요청` | 협업 비교, 두 모델의 계획 검토, 세 모델의 병렬 검토. sprint는 현재 프로젝트에 직접 변경을 만들 수 있다. Trio sprint 구현 담당은 Codex다. |
| `/bg 요청`, `/jobs [번호]`, `/cancel 번호`, `/dashboard` | 세 CLI 백그라운드 검토, 목록·결과, 취소, 자동 갱신 보드. 현재 실행이 끝나면 검토도 종료된다. |
| `/queue add 요청`, `/queue list` | 별도 프로세스에서 영속 검토. show·cancel·resume은 작업 ID를 받는다. |
| `/service status`, `/service start`, `/service submit A \| B \| C` | 기존 Go 서비스의 작업 등록·조회·메시지·취소·재시도·중지. 시작 시 대기 작업에 편집·명령 실행 권한이 부여될 수 있다. |
| `/team auto 목표`, `/team start A \| B \| C` | 별도 Git 작업 트리에서 구현·검토. status·show·monitor·send·resume·retry·reassign·finish·review·apply를 지원한다. apply ID --pick은 파일 또는 변경 구간을 고른 뒤 최종 패치를 다시 확인한다. |
| `/team ask ID claude 질문` | 지정한 제공자에게 통합 폴더에서 읽기 전용으로 질문한다. 동료 보고서 일부가 전달되며 답변은 팀 기록에 남는다. |
| `/team verify ID check.mjs` | 신뢰하는 Node 테스트를 통합 폴더에서 실행한다. 승인 후 실패 시 Codex가 최대 두 번 수정한다. 검증 통과 후 다시 검토하며 원본 적용에는 별도 승인이 필요하다. |
| `/team isolated ID check.mjs` | Git에 등록된 파일의 복사본을 Docker에서 검사한다. 지정 이미지가 로컬에 있어야 하며 Docker가 없으면 검사를 중단한다. |

검증 실패·취소 후 검증이 완료되지 않았거나 검증한 변경 내용이 달라지면 다시 검증해야 한다. 테스트를 실행하기 전 승인 요청을 거절하면 기존 상태를 유지한다.

### 변경 구간 선택

`/team apply ID --pick`에서 Ctrl+Y는 파일 전체 포함, Ctrl+N은 제외다. 일반 텍스트 수정에 변경 구간이 둘 이상 있으면 H를 눌러 구간마다 Ctrl+Y 또는 Ctrl+N으로 결정할 수 있다. 새 파일·삭제·이름 변경·권한 변경·바이너리 패치는 파일 단위로만 선택한다. Esc를 누르면 전체 선택을 취소한다.

최종 확인에서는 Tab과 Shift+Tab으로 선택한 파일을 살펴본다. **이때 Ctrl+Y는 선택한 패치 전체에 적용된다.** 현재 화면만 승인하는 키가 아니다.

## 호환 범위

- 외부 전송과 편집 확인 창에서 Ctrl+Y로 승인하고 Esc로 중단한다. 파일별 선택에서 Ctrl+N은 현재 파일만 제외한다. 외부 프로세스에서 이미 수행한 쓰기는 취소해도 남을 수 있다.
- `/team list`와 `/team status`는 현재 프로젝트에 저장된 팀을 표시한다. 재시작 후에도 `/team show ID`로 기록을 읽을 수 있다. 저장 상태는 실시간 실행 여부를 보장하지 않는다. 이전 세션의 편집 권한과 검토 승인은 복원하지 않는다.
- `/team resume ID`는 Go에서 생성한 팀의 미완료 작업을 재시도하거나 통합·검토를 이어간다. 원본 Git 루트가 깨끗하고 기준 커밋, 작업 트리 등록, 완료 패치가 일치해야 한다. 충돌은 merged 폴더에서 해결하고 git add 후 재개한다. 재시작 후 적용 대기 상태는 다시 검토하며, 원본 적용은 별도로 `/team apply ID`에서 승인한다. 다른 세션이 실행 중인 팀, 준비 실패, 이미 적용된 팀은 재개할 수 없다.
- `/team retry ID 모델`은 지정한 실패 모델의 작업만 다시 실행한다. `/team retry ID`는 선행 작업을 기다리던 역할까지 재시도한다. `/team reassign ID codex claude 추가지시`는 중단된 미완료 codex 작업을 원래 작업 폴더에서 claude가 이어받게 한다. 편집 승인 후 실행하며 남은 작업이 있으면 통합을 보류한다. 역할 이름은 원래 폴더 기준으로 유지한다.
- 실행 중 모니터가 자동으로 열린다. 다른 터미널에서는 `/team monitor ID`로 1초마다 저장 상태를 읽는다. Tab은 작업자 전환, D는 변경 요약, I는 추가 지시, P는 우선 요청이다. Enter로 지시를 보내고 Esc로 입력을 취소한다. 우선 요청은 우편함 메시지로 전달되며 실행 순서를 강제하지 않는다. 입력 중이 아닐 때 Esc는 해당 터미널의 명령만 중단한다.
- 텍스트 모델의 이미지 설명에는 `--vision-model`을 우선 사용한다. 생략하면 사용자 설정과 신뢰한 프로젝트 설정의 `visionModel`을 설치된 로컬 목록에서 확인한다. 설정도 없으면 기존 자동 탐색을 사용한다. 외부 제공자에서는 이미지·자동 웹 문맥·@경로 확장을 제외한다. /edit는 외부 편집기로 임시 파일을 열며 /rewind는 모델 편집에만 적용한다.
- `/mcp add`에서 공백이 포함된 인수는 작은따옴표나 큰따옴표로 묶는다. 예를 들어 `/mcp add local -- "C:\Program Files\Example\server.exe" "한글 인수"`처럼 입력한다. Windows 경로의 역슬래시는 그대로 보존한다. 서버 연결은 사용자가 직접 시작한다.
- 기본 명령 등록 수는 JS와의 동작 일치율이 아니다. 실제 계정 인증, 실제 모델의 결과, OS별 터미널·편집기·클립보드, 장기 협업과 배포 검사는 별도다.

## 재검사

```powershell
go test -count=1 ./internal/team ./cmd/ollacode-agent-preview
go test -race -count=1 -run 'TestTeam|TestNativeTeamHistory|TestChatEventLoop' ./internal/team ./cmd/ollacode-agent-preview
go vet ./internal/team ./cmd/ollacode-agent-preview
```

기본 명령 비교 검사는 원본 JS와 Node가 필요하다. 외부 제공자 검사는 테스트 전용 PATH에서 저장소의 fakecli를 사용한다. MCP 검사는 Go 미리보기 바이너리를 임시 빌드해 실제 코드 탐색 도구를 호출한다.
