# 3.4단계 업데이트 확인과 배포 서명 검증

2026-12-23 · Windows amd64 · Go 1.26.0 · Node 24.21.0 · npm 11.19.0

[격리 검사](stage3.4-verify.md) 커밋 `730d465`에서 이어진 미리보기다.
`src/channel.js`, `src/update.js`, `src/permissions.js`는 `local-2.0.22`와 같다.

## 실행

```powershell
go build -o dist/ollacode-queue-preview.exe ./cmd/ollacode-queue-preview
.\dist\ollacode-queue-preview.exe update check --base-version 2.0.22
```

`--base-version`은 기본 설치본의 실제 정식 버전이다. 개발 트리의
`2.1.0-alpha.0`은 원본의 숫자 세 부분 규칙에 맞지 않아 자동 추정하지 않는다.
`~/.ollacode/updates/state.json`에 활성 슬롯이 있으면 그 슬롯의 패키지 버전을 우선한다.
기존 JS로 등록한 채널과 공개키를 읽는다. GitHub 채널이면 공개 릴리스 API에 접속한다.

| 조건 | 출력과 종료 코드 |
| --- | --- |
| 같은 버전 또는 낮은 버전 | 최신 상태 · 0 |
| 상위 버전이고 패키지 해시와 서명이 일치 | 업데이트 후보와 서명 검증 결과, 미설치 표시 · 0 |
| 채널 꺼짐, 잘못된 버전, 다운로드 또는 검증 실패 | 표준 오류에 사유 · 1 |

Go 명령은 설치, 자동 확인, 설정 변경, 슬롯 전환을 수행하지 않는다. 확인 시각과 잠금 파일도 쓰지 않는다.
업데이트 정보의 버전은 채널이 제시한 값이다. 기존 서명은 tgz 바이트에만 적용된다.
설치 직전의 재검증, 패키지 내부 버전 대조, 설치 후 실행 검사와 롤백은 JS가 계속 담당한다.

## 검증 규칙

- 로컬 채널은 등록된 절대 경로의 JSON과 같은 폴더에서 `ollama-agent-cli-VERSION.tgz`를 읽는다.
  GitHub처럼 로컬에도 JSON 2,000,000바이트, 파일 32 MiB 상한을 적용했다.
- GitHub는 정식 태그, 지정 저장소의 정확한 파일 URL, 크기, SHA-256과 `.tgz.sig`를 확인한다.
  HTTPS로 허용된 세 호스트에만 리디렉션한다. 상위 버전일 때만 파일을 내려받는다.
  요청별 제한은 리디렉션 포함 20초, 전체 제한은 90초다.
- 두 채널 모두 등록된 Ed25519 공개키가 필요하다. Base64는 공백, 패딩 생략, URL용 표기도 처리한다.
- 독립판 시험용 `VerifyNative`는 별도 서명을 JSON 원문 바이트로 검증한다.
  `version`, `os`, `arch`, `sha256`을 사용하며 실행 중인 Go의 OS와 아키텍처,
  상위 버전 및 바이너리 해시가 모두 맞아야 한다. 아직 제품 배포 형식으로 확정하지 않았다.
  실제 파일 실행이나 교체는 하지 않는다.

## 자체 검사

```powershell
go vet ./internal/update ./cmd/ollacode-queue-preview
go test -count=1 -cover ./internal/update ./cmd/ollacode-queue-preview
go test -race -count=2 ./internal/update ./cmd/ollacode-queue-preview
node internal/update/testdata/qa06.mjs
node scripts/restart-test.js
```

- 원본 JS의 인증 11건, 릴리스 선별 11건을 Go와 대조했다. 패딩 생략·공백·URL용 표기에서
  차이를 재현하고 수정한 후 22건 모두 일치했다. 모의 GitHub 응답으로 출처, 자격 증명이 있는 URL,
  리디렉션 제한, 누락 서명, 잘린 파일 및 취소를 확인했다.
- 임시 홈에서 원본 JS로 로컬 채널을 등록하고 Node가 없는 PATH로 Windows 미리보기를 실행했다.
  2.0.22에서 2.0.23 후보 확인, 동일 버전, 변조, 서명 누락 네 경우에 상태와 슬롯이 보존됐다.
- 기존 QA-01·06 재현 스크립트를 각각 임시 홈에서 실행해 두 결함 모두 재현되지 않았다.
  QA-06 원본은 정적 검사이므로 별도 실험을 추가했다. Node, npm, tar가 필요하다.
  임시 홈에 원본 JS 세 파일과 시험 패키지를 두고 네트워크 응답을 대체한다.
  다운로드 도우미, 오프라인 npm, 설치 후 두 명령에 관찰 모듈을 미리 로드했다.
  네 자식 모두 시험용 환경 변수가 없었고 JS 슬롯 복원까지 통과했다.
- 워커 강제 종료 후 재시작과 경합 검사 2회도 통과했다. 경합 검사에는 MSYS2 UCRT64 GCC와
  영문 임시 경로를 사용했다. Windows·Linux·macOS의 amd64·arm64 빌드 6종 중 Windows amd64만 실행했다.

실제 GitHub 릴리스, 독립판 파일 교체와 실패 복구, 공용 `update.check` 연결, 전체 회귀 검사,
공식 리뷰와 QA 및 병합은 남아 있다.
