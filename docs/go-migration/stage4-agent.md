# 4단계 에이전트 실행 루프

2026-12-23 · Windows amd64 · Go 1.26.0 · Node 24.21.0

[기존 문맥·예약·Ollama 패키지](stage4-parts.md)를 이용해 `src/agent.js`의
모델 응답과 도구 실행 루프를 `internal/agent`에 옮겼다. [업데이트 미리보기](stage3.4-update.md)
커밋 `ea1cba9`에서 이어진 별도 작업이다. 설치본과 기존 JS 진입점은 그대로다.

## 실행

```powershell
go build -o dist/ollacode-agent-preview.exe ./cmd/ollacode-agent-preview
.\dist\ollacode-agent-preview.exe --model llama3.1:8b -p "안녕하세요"
.\dist\ollacode-agent-preview.exe --model llama3.1:8b --file README.md --max-turns 4 -p "README.md를 읽고 실행 절차를 요약해 줘"
```

사용할 모델이 준비된 로컬 Ollama(`127.0.0.1:11434`)에 요청 한 건을 보낸다.
응답은 표준 출력, 경고와 오류는 표준 오류로 전달한다. 종료 코드는 완료 0, 오류 1, 반복 중단 또는 라운드 한도 2다.
미리보기는 기본 모델 옵션과 사용자 설정의 Ollama 정책을 사용한다. 도구는 기본적으로 없다.
`--file`로 지정한 프로젝트 상대 경로 한 곳만 `read_file`에 제공한다. 모델 요청과 파일 읽기 전에
정책을 확인하고, 제한 경로 검사와 기존 도구의 파일 검사를 적용한다. 읽기 결과는 모델로 전달된다.
쓰기, 셸, MCP 실행, 설치 변경, 대화 저장은 지원하지 않는다.

## 루프 동작

- `Agent.Run`은 한 요청씩 실행한다. 각 라운드에서 문맥을 준비하고 스트림을 합친다.
  사용자 요청에 붙인 웹 발췌는 첫 라운드 전송에만 쓴다. 긴 도구 결과는 전송용으로 요약하고 원문을 보존한다.
- 도구 인수를 검사한 다음 허용된 실행기에 넘긴다. 권한 판단은 실행기가 담당한다.
  제한 모드에서 읽기와 편집이 한 응답에 섞이면 편집을 보류한다. 본문에 출력된 JSON은 실행하지 않는다.
- 2라운드 연속 진전이 없으면 전략 변경을 요청한다. 같은 실패가 3라운드 반복되거나 다른 실패도
  6라운드 연속 쌓이면 멈춘다. 반복 조회 및 MCP 검색은 원본의 중복 판정을 따른다.
- 도구 또는 thinking 미지원 오류가 오면 해당 옵션을 제거하고 같은 라운드를 재시도한다.
  대화형 재연결은 첫 응답 전 한 번만 허용한다. 부분 응답이나 호출을 받은 뒤에는 다시 보내지 않는다.
- 취소된 스트림의 늦은 출력은 버린다. 배치 중 취소되면 남은 호출에 중단 결과를 남겨 다음 대화의
  호출과 결과가 짝을 이루게 한다. 원본 JS는 이때 남은 호출에 결과를 붙이지 않는다.
- `Warm`은 선택적으로 호출하는 동기식 예열이다. 문맥이 75% 이상이거나 긴 도구 결과가 남으면 건너뛴다.
  미리보기는 자동으로 예열하지 않는다.

## 자체 검사

```powershell
go vet ./internal/agent ./cmd/ollacode-agent-preview
go test -count=1 -cover ./internal/agent ./cmd/ollacode-agent-preview ./internal/convo ./internal/ollama
go test -race -count=2 ./internal/agent ./cmd/ollacode-agent-preview
node scripts/build-core.mjs
node --test test/tool-rounds.test.js test/context.test.js
node scripts/chat-test.mjs .
node scripts/chat-test.mjs . --escape
```

- 차등 검사는 Node와 저장소의 JS 의존성이 필요하다. 이번에는 잠금 파일 기준으로
  `npm.cmd ci --offline --ignore-scripts --no-audit --no-fund --omit=optional`을 사용했다.
  기본 비교 대상은 현재 트리다. `OLLACODE_TARGET`에 기준판 루트의 절대 경로를 지정하면 해당 JS를 읽는다.
- 현재 트리 및 2.0.22에서 각각 고정 응답 12개 시나리오의 모든 요청 메시지, 저장 기록, 도구 실행 순서,
  종료 사유가 Go와 일치했다. 비교 시 시스템 프롬프트와 사용자 입력을 고정하고 모델과 도구 결과를 모의 처리했다.
- 로컬 HTTP 서버로 스트리밍, 실제 Go 읽기 도구, 다른 경로·중복 경로 인수 차단, 파일 보존 및 종료 코드를 검사했다.
  별도 Go 테스트에서는 60줄 응답과 예약·취소를 `convo.Pending`과 연결해 Tab, Esc, Ctrl+X 동작을 확인했다.
- Go 네 패키지 검사와 변경한 두 패키지의 경합 검사 2회가 통과했다. 기존 JS 검사 22건,
  채팅 스크립트 기본·Esc 모드도 임시 홈에서 통과했다. 이 두 화면 검사는 기존 JS 경로에서 실행했다.
- Windows·macOS·Linux의 amd64·arm64 빌드가 통과했다. 실행은 Windows amd64에서만 확인했다.
  실제 모델, 다른 OS 실행, 전체 회귀 및 공식 QA는 미실행이다.

## 남은 작업

실제 키 입력과 예약·취소 연결, 이미지와 웹 문맥 수집, 도구 승인·편집·실행 취소와 세션 저장,
제품용 프롬프트 및 모델 선택, 공용 연결부 통합과 리뷰가 남아 있다.
