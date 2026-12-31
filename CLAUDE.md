# PBai_backEnd

PBai의 Go API 서버다. 프론트는 별도 저장소 [PBai_front](https://github.com/1ncarnati0n/PBai_front)이고, 같은 부모 폴더에 나란히 클론한다.

- 시작 전에 [docs/history.md](docs/history.md)를 읽는다. 지금 상태, 결정한 것과 그 이유, 함정, 다음 할 일이 있다.
- 설계는 [ARCHITECTURE.md](ARCHITECTURE.md)를 본다. Rust 규칙은 옮기지 않기로 했다(2026-12-20, history.md §6 맨 위). [docs/port-inventory.md](docs/port-inventory.md)는 참고용이고, 줄 번호는 태그 `legacy-rust` 기준이다.
- 응답과 문서는 한국어로 쓴다.
- 실주문은 구현하지 않는다. 키와 토큰은 서버 환경 변수에만 둔다. `.env`, `data/`, DB 파일은 커밋하지 않는다.
- 기존 데이터는 지우거나 덮어쓰지 않는다. 커밋과 push는 아래 브랜치 규칙을 따른다. `main`에는 요청받았을 때만 올린다.
- API를 바꾸면 `make generate`를 돌리고 `contracts/openapi.json`을 함께 커밋한다. 프론트에서는 `pnpm sync:api`를 돌린다.
- 끝났다고 말하기 전에 `make verify`를 돌린다.

## 브랜치 (2026-12-31 결정)

`stage` → `main`, 둘만 쓴다. 혼자 개발하므로 개발 브랜치와 PR은 만들지 않는다. 두 저장소가 같다.

- **`stage`:** 모든 작업을 여기서 하고 커밋한다. `make verify`를 통과하면 push하고, 사용자가 써 보며 확인한다.
- **`main`:** 믿고 쓰는 버전이다. 실계좌(LIVE)에는 이것만 연결한다. 사용자가 올리자고 할 때만 `git merge --ff-only stage`로 올린다. `main`에서 바로 고치지 않는다.
- **급한 버그:** 이것도 `stage`에서 고치고 확인한 뒤 `main`에 올린다.
- **API가 바뀔 때:** PBai_front와 짝으로 올린다. 필드를 더할 때는 백엔드를 먼저, 지우거나 이름을 바꿀 때는 프론트를 먼저 올린다. `main`에도 같은 때에 올린다.
