import fs from 'node:fs';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
export const PONYTAIL_LEVELS = ['off','lite','full','ultra'];
const packageRoot = fileURLToPath(new URL('../', import.meta.url));
export const { version: VERSION, gitHead } = JSON.parse(fs.readFileSync(path.join(packageRoot, 'package.json'), 'utf8'));

export function installedVersion() {
  const gitDir = path.join(packageRoot, '.git');
  let commit = gitHead?.slice(0, 7);
  if (fs.existsSync(gitDir)) {
    const git = spawnSync('git', ['--git-dir', gitDir, 'rev-parse', '--short=7', 'HEAD'], {
      cwd: packageRoot, encoding: 'utf8', windowsHide: true, timeout: 1500,
    });
    if (git.status === 0) {
      commit = git.stdout.trim();
      const state = spawnSync('git',['--no-optional-locks','status','--porcelain','--','src','bin','package.json'], {
        cwd:packageRoot, encoding:'utf8', windowsHide:true, timeout:1500,
      });
      if (state.status===0 && state.stdout.trim()) return VERSION+' ('+commit+' + local)';
    }
  }
  return /^[\da-f]{7,64}$/i.test(commit ?? '') ? `${VERSION} (${commit})` : VERSION;
}

export const USAGE = `ollacode ${VERSION} — 코딩 에이전트 CLI (Ollama · Codex · Claude · Antigravity)

사용법:
  ollacode                      대화형 모드
  ollacode setup                설치 및 CLI 옵션 호환성 검사
  ollacode study                 로컬 사용성 평가 기록
  ollacode doctor --compat      버전 변경과 누락된 실행 옵션 표시
  PgUp 대화 기록 · 응답 중 Enter 예약 · Tab 우선 전송 · Esc 중단 후 보류
  Ctrl+P 예약 보류 · Ctrl+X 응답과 예약 모두 취소 · /pending 관리 · /recover 중단 복구
  /start 시작 안내 · /newskill 이름 · F1 홈 · Ctrl+O 도구 기록 · /mode · /model · /effort · /accounts
  /team · /changes · /transcript · /archive · /rewind · /profile · /role · /window
  /team retry ID 모델 · /team apply ID --pick
  ollacode "질문"               첫 메시지와 함께 대화형 모드 시작
  ollacode -p "질문"            한 번 실행하고 종료 (파이프 입력도 가능)
  ollacode trio "요청"          Claude · Codex · Antigravity 동시 검토
  ollacode checkpoint save|list|restore ID   Git 파일 백업 및 별도 복원
  ollacode trust [allow|revoke]  현재 프로젝트 설정 신뢰 관리
  ollacode update status | install 파일.tgz SHA256 | rollback | github 공개키.pem | watch 채널.json 공개키.pem | check | off
  ollacode doctor                CLI 설치 및 버전 진단
  ollacode usage [개수|all|cost]     프로젝트 작업별 토큰
  ollacode diff [--staged] [파일]  Git 변경 비교
  실시간 대화  /live claude|codex|antigravity 요청 · /live stop
  자동 분담    /team auto 목표 · /dashboard 작업 보기
  병렬 구현    /team start 작업1 | 작업2 | 작업3 · /team show ID · /team apply ID
  ollacode service autostart on | off | status   로그인 시 작업 서버 제어
  ollacode isolate check.mjs    Docker로 추적 파일 사본 격리 검증
  통합 격리    /team isolated ID 테스트파일
  ollacode service start | submit "A | B | C" | status | show ID | send ID 지시 | cancel ID | retry ID | stop
  통합 검증    /team verify ID 테스트파일 · 실패 시 최대 2회 수정
  ollacode sandbox 모델 파일 요청    지정한 파일 하나만 제한 검토
  ollacode queue add 요청 | list | show ID | cancel ID | resume ID
  작업 관리    /dashboard · /git · /bg 요청 · /jobs · /cancel 번호 · /checkpoint
  대화형 명령: /plan 요청 · /review [--staged] · /fork [이름] · /doctor
                /edit 경로 · /diff · /trio plan|sprint 요청 · /usage
  ollacode -c                   마지막 대화 이어하기
  ollacode --resume             이어할 대화 선택
  ollacode mcp [하위명령]       MCP 서버 관리 (ollacode mcp help)
  ollacode mail 팀ID 모델|all 메시지   실행 중인 작업자의 우편함에 전달
  ollacode project-check         파일 인덱스 규모·소요 시간·누락 점검
  ollacode collab               협업 방식 비교
  ollacode duo-mcp [--root 폴더]  Duo 협업 MCP 서버 (stdio)
  ollacode skills [검색어]      스킬 목록

옵션:
      --provider <이름>         ollama (기본), codex, claude, antigravity
  -m, --model <이름>            선택한 provider의 모델
  -p, --print <프롬프트>        비대화형 실행
  -i, --image <경로>            이미지 첨부 (여러 번 사용 가능)
  -f, --fast                    빠른 모드 (저사양 PC용)
      --ponytail <레벨>         Ponytail 모드 (${PONYTAIL_LEVELS.join('|')})
      --yolo                    모든 도구를 확인 없이 실행
      --one-shot                편집 모드에서 요청별 새 외부 프로세스 사용
      --restricted              기본 에이전트의 파일 경로 제한 및 셸·MCP 차단
      --no-mcp                  MCP 서버 연결 안 함
      --max-turns <횟수>        요청당 모델 응답 라운드 한도 (기본 30)
      --budget <토큰>           작업별 호출 예산 · /budget · /auto 요청
      --ctx <토큰>              컨텍스트 길이 (num_ctx)
  -v, --version                 버전
  -h, --help                    도움말`;

