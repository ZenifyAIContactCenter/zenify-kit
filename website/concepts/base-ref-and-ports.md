---
title: Base ref và port block
---

# Base ref, hotfix base, port block

## Tổng quan

Mỗi repo trong workspace có một branch tích hợp riêng (`staging`, `develop`, `main`, ...) và một cách resolve base riêng cho hotfix. Nếu một skill hardcode tên branch, nó đúng ở repo này và sai âm thầm ở repo kế bên.

`.claude/worktree.json` khai báo base như một fact của repo. Kit đọc file này khi cần thay vì đoán. Cùng file đó cấp cho mỗi repo một khối port riêng, để nhiều worktree ở nhiều repo chạy song song không trùng port.

## Cách hoạt động

Ví dụ thật, `.claude/worktree.json` của chính repo `zenify-kit`:

```json
{
  "abbrev": "kit",
  "baseRef": "origin/main",
  "worktreeDir": ".worktrees/",
  "copy": [".claude/settings.local.json"],
  "deps": "none",
  "portEnv": "PORT",
  "portRange": [3750, 3799]
}
```

| Trường | Ý nghĩa |
|---|---|
| `baseRef` | branch gốc mặc định cho `zenify wt new --type feat/fix` |
| `portRange` | khối 50 port riêng của repo này (3750–3799) |
| `portEnv` | tên biến môi trường worktree đọc port từ đó |
| `deps` | `none` ở đây vì kit không có `node_modules` để seed |

Hotfix có một hàm resolve base, dùng chung cho `zenify wt new --type hotfix` và `zenify hotfix baseref <repoPath>`, nên hai lệnh luôn ra cùng một ref.

- Có `hotfixBaseRef` thì dùng nó. `custom` bắt buộc có, thiếu thì lỗi.
- `staging`, `standalone` hoặc không khai mà không có `hotfixBaseRef` thì dùng `baseRef`. `wt new` cảnh báo `wt: no hotfixBaseRef declared — branching this hotfix from <base>`.
- `release-latest` báo lỗi. Chiến lược này đoán nhánh `release<N>` lớn nhất, và khi team thôi cắt nhánh release thì nhánh đó trông như mới nhất dù đã cũ.
- Cờ `--base` của `wt new` luôn thắng.

```mermaid
flowchart LR
  A["zenify wt new --type hotfix"] -->|có --base| B["Dùng --base"]
  A -->|có hotfixBaseRef| C["Dùng hotfixBaseRef"]
  A -->|release-latest| E["Báo lỗi"]
  A -->|không có gì| D["Dùng baseRef, kèm cảnh báo"]
  class A action
```

*Thứ tự ưu tiên khi resolve base cho hotfix*

Repo không khai báo gì vẫn nhận branch tích hợp làm base mà không báo lỗi. Vì vậy `/znf:hotfix` đối chiếu base với tag release: base không chứa tag release mới nhất thì skill hỏi bạn trước khi tạo worktree. `zenify wt url <slug>` in port đã cấp cho worktree.

## Base thật của worktree: `zenify wt base` {#wt-base}

`baseRef` là base mặc định của repo, còn một worktree có thể được cắt từ branch khác (ví dụ chồng PR lên một feature branch). Skill cần merge-base đúng với base thật, không phải trunk của repo, nên kit có lệnh in nó ra:

```sh
zenify wt base
```

Lệnh in đúng một dòng, là ref đầu tiên có giá trị theo thứ tự: `wt.base` (git config của worktree, do `wt new` ghi lúc tạo), rồi `baseRef` trong `.claude/worktree.json`, rồi `origin/main`. Vì stdout chỉ có ref và xuống dòng nên dùng được trong `$(zenify wt base)`. Khi phải lùi về `origin/main` (không có `wt.base` lẫn `baseRef`), lệnh vẫn thoát 0 nhưng in thêm một dòng cảnh báo ra stderr `wt base: no wt.base or baseRef found; using origin/main`, để bạn biết merge-base đang tính với trunk mặc định. Ví dụ thật trong một repo tạm, đặt `wt.base` rồi bỏ nó đi:

```text
$ git config --worktree wt.base origin/staging
$ zenify wt base
origin/staging
$ git config --worktree --unset wt.base
$ zenify wt base
origin/main
wt base: no wt.base or baseRef found; using origin/main      # dòng này ra stderr
```

Các skill `ship` và `subagent-driven-development` tính merge-base bằng lệnh này.

## Check do repo khai: `zenify wt checks` {#wt-checks}

Repo khai lệnh lint/test/type của mình trong `.claude/worktree.json`, để `znf:ship` và `/znf:fix` chạy đúng các lệnh đó thay vì đoán `pm run lint` (chỉ hợp repo Node):

```json
"checks": [
  {"name": "lint", "run": "ruff check app tests", "paths": ["app/**", "tests/**"]},
  {"name": "test", "run": "pytest tests/unit"}
]
```

`name` là chữ thường, số, `-` hoặc `_`, không trùng nhau. `run` chạy từ gốc repo. `paths` là glob tính từ gốc repo: `**` đi qua nhiều thư mục, `dir/` là cả thư mục, bỏ trống thì áp cho mọi thay đổi.

`zenify wt checks` in `<name><TAB><run>` cho các check áp cho file đã đổi so với `zenify wt base`. Thoát 0 và rỗng: có khai nhưng không check nào phủ. Thoát 3: repo không khai `checks`, skill lùi về cách cũ. Thoát 1: khai sai, sửa `worktree.json` chứ không lùi âm thầm. `--all` in mọi check, bỏ qua file đã đổi.

## Liên quan

- [Worktree theo slug](/concepts/worktree-per-slug): nơi `--base` được dùng.
- Tham chiếu lệnh: [`zenify wt config`](/reference/cli/zenify_wt_config), [`zenify wt base`](/reference/cli/zenify_wt_base).

## Lưu ý

- Fetch trước, resolve sau. Thứ tự này không đảo được. Resolve base hotfix trước khi fetch thì ref local có thể đứng sau remote, và hotfix tách từ bản cũ. Lỗi này chỉ lộ khi merge. `zenify wt new` bản hiện tại tự fetch trước khi resolve, nhưng bản cũ có thể chưa, nên bạn vẫn fetch tay trước khi gọi.
- Hai repo trùng port block làm hai worktree ở hai repo tranh nhau một port khi chạy song song. Khi thêm repo mới, đọc `portRange` của các repo lân cận trước khi chọn khối tiếp theo.

<!-- Nguồn (cho người bảo trì, không hiển thị):
- `.claude/worktree.json` (repo `zenify-kit`, đọc trực tiếp)
- `./zenify wt config --help`
- `internal/plugin/assets/znf/skills/discipline/SKILL.md` §8 (base là fact khai báo, hotfix resolve sau fetch)
-->
