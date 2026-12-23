# 4단계 이미지·프로젝트 문맥·예약 입력

2026-12-23 · Windows amd64 · Go 1.26.0 · Node 24.21.0

[실행 루프](stage4-agent.md) 커밋 `2bde539`에 입력 처리를 연결했다.
별도 Go 미리보기에서 동작한다. 설치된 CLI와 JS 연결부는 그대로 유지했다.

## 실행

```powershell
go build -o dist/ollacode-agent-preview.exe ./cmd/ollacode-agent-preview
.\dist\ollacode-agent-preview.exe --model llama3.1:8b --chat
.\dist\ollacode-agent-preview.exe --model llama3.1:8b --web-context -p "페이지 구조를 설명해 줘"
.\dist\ollacode-agent-preview.exe --model llama3.1:8b --image demo.png --vision-model qwen3-vl:4b-instruct -p "주요 색상을 알려 줘"
```

로컬 Ollama와 설치된 모델을 사용한다. 이미지 예제는 현재 폴더에 `demo.png`가 있어야 한다.
`-p`와 `--chat` 중 하나를 선택한다. 로컬 파일은 지정한 옵션과 사용자 정책이 허용할 때만 읽는다.

- `--image`는 첫 요청에 붙일 프로젝트 상대 경로다. 여러 번 지정하면 입력 순서를 유지한다.
  PNG, JPEG, WebP, GIF, BMP 확장자와 파일당 20,000,000바이트 제한을 확인한다.
  현재 모델이 비전을 지원하면 직접 첨부한다. 텍스트 모델이면 지정된 설명 모델 또는 설치 목록에서
  비전을 지원하는 첫 모델을 쓴다. 설명이 실패하면 경고와 실패 정보를 붙여 텍스트 요청을 계속한다.
  직접 첨부한 이미지나 이미지 설명은 대화 중 후속 문맥에 포함될 수 있다.
- `--web-context`는 명시적으로 켜야 한다. 현재 폴더의 HTML·CSS·JS 파일에서 관련 코드 일부를 추출한다.
  하위 폴더는 탐색하지 않는다. 후보가 8개를 넘거나 문맥 여유가 부족하면 생략한다. 민감한 파일명,
  바이너리, 256 KiB 초과 파일은 제외하고 기존 마스킹을 적용한다. 발췌는 첫 라운드에만 전송한다.
  미리보기의 `--file`은 별도로 지정한 한 파일에만 읽기 도구를 허용한다.
- `--chat`은 Bubble Tea로 키를 받고 `agent.Turns`가 요청의 실행 순서와 취소를 관리한다.
  취소한 요청이 끝나야 다음 요청을 시작한다. 늦게 도착한 이전 요청의 출력은 버린다.

| 입력 | 동작 |
| --- | --- |
| Enter | 전송 또는 최대 8건 예약 |
| Tab | 현재 요청을 중단하고 새 요청을 먼저 실행 |
| Esc | 현재 요청을 중단하고 예약 보류 |
| Ctrl+P | 현재 요청을 유지하고 예약만 보류 |
| Ctrl+X | 현재 요청 중단 및 예약 전체 삭제 |
| Ctrl+D | 실행 중인 요청을 취소하고 종료 |
| PgUp / PgDown / End | 줄 단위 기록 이전·다음·끝 이동 |
| `/pending` | 예약 목록 조회 |
| `/pending first 2`, `/pending edit 1 새 요청`, `/pending remove 1` | 이동·수정·삭제 |
| `/pending pause`, `/pending resume`, `/pending clear` | 보류·재개·전체 삭제 |

명령은 예약할 수 없다. 복구된 명령은 검토용 텍스트로 보류하는 기존 `convo.Pending`을 사용한다.
디스크 복구 기록의 자동 불러오기나 백그라운드 `/queue` 실행은 제공하지 않는다.

## 검증 기록

```powershell
go vet ./internal/agent ./cmd/ollacode-agent-preview
go test -count=1 -cover ./internal/agent ./cmd/ollacode-agent-preview ./internal/convo ./internal/ollama
go test -race -count=2 ./internal/agent ./cmd/ollacode-agent-preview
```

- 웹 발췌로 사용자 메시지를 다시 만들 때 이미지가 빠지는 오류를 재현했다. 전송용 복사본의 본문만 바꿔 해결했다.
  웹 문맥 6개 조건을 JS와 대조했다. 별도 모의 HTTP 검사로 직접 첨부, 비전 모델 자동 선택과 지정,
  모델 부재, 조회 중 취소, 정책과 용량 제한을 확인했다.
- 앞선 답변이 예약 요청 시작과 동시에 사라지는 문제를 재현해 대화 기록을 이어 붙이도록 수정했다.
  키와 붙여넣기 이벤트를 주입한 Bubble Tea 루프 검사, 초안·커서 보존, 오래된 출력 무시, 복구 명령 보류,
  경합 검사 2회가 통과했다. 실제 터미널 화면을 육안으로 확인하지는 않았다.
- 기존 JS pending·context·recovery·scrollback 검사 18건과 chat-test 기본·Esc가 임시 홈에서 통과했다.
  Go 검사 기본 비교 대상은 현재 트리이며 2.0.22 대조에는 `OLLACODE_TARGET`을 기준판 루트로 지정했다.
- 로컬 실모델 검사는 별도로 켠 경우에만 실행한다. `OLLACODE_TEST_LLAMA=1`의 `TestLocalLlama`는
  llama3.1:8b로 임시 파일 읽기, ORANGE를 BLUE로 한 번 교체, 고정 echo 명령을 실행했다.
  각 도구는 시험용 경로와 인수가 정확히 일치할 때 한 번만 실행한다. 셸 단독 검사와 세 작업 일괄 검사가 통과했다.
  `OLLACODE_TEST_VISION=1`의 `TestLocalVision`은 직접 생성한 빨간 정사각형의 색을
  qwen3-vl:4b-instruct가 설명하고 llama3.1:8b가 답하는 검사에 통과했다.
- Windows·Linux·macOS의 amd64·arm64 빌드가 통과했고 실행은 Windows amd64에서 확인했다.

일반 미리보기에는 쓰기·셸 실행을 열지 않았다. 제품 연결, 클립보드와 본문 파일 참조,
편집 승인과 실행 취소, 세션 저장·복구 연결, 공식 리뷰·전체 QA·병합은 남아 있다.
