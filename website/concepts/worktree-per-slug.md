---
title: Worktree theo slug
---

# Worktree theo slug

## Tổng quan

Sửa code trực tiếp trên checkout chính dễ gây hai vấn đề: một bản dở dang chặn tác vụ khác, và hai phiên làm việc ghi đè nhau trên cùng thư mục. `wt` cô lập mỗi tác vụ vào một worktree git riêng, với branch, port và `.env` riêng. Checkout chính luôn sạch và chỉ dùng để đọc hoặc giữ record.

Một tác vụ gồm nhiều bước và nhiều lần sửa vẫn chỉ dùng một worktree. Đơn vị của worktree là slug.

## Cách hoạt động

```mermaid
flowchart LR
  A["git fetch origin"] --> B["zenify wt new"]
  B --> C["Sửa, commit, push"]
  C --> D["Mở PR"]
  D --> E["Merge"]
  E --> F["zenify wt sweep"]
  class B,F action
  class C,D,E user
```

*Vòng đời một slug, từ tạo worktree đến dọn dẹp*

Lệnh tạo worktree đầy đủ:

```sh
git fetch origin
zenify wt new <slug> --type feat --base origin/<base>
```

Slug đặt tên cho toàn bộ vòng đời này. Nó trở thành tên branch `<user>/<type>/<slug>` và tên thư mục worktree. `<user>` là `git config user.name` của bạn (ký tự không hợp lệ trong tên branch đổi thành `-`); chưa đặt `user.name` thì lấy phần trước `@` trong `git config user.email`. Repo khai `user` trong `worktree.json` thì dùng giá trị đó.

Yêu cầu nêu một việc Plane (ví dụ Copy prompt của Zenie: `/znf:cook ZEN-<a> <tiêu đề>`) thì trước spec, chẩn đoán hay `wt new`, agent đọc toàn bộ việc qua MCP: `item_read` (`zenify-zenie`) cho `ZEN-<a>`, `workitem` (`zenify-plane`) cho `OPS-<a>` hoặc khi `item_read` lỗi. Vì vậy prompt chỉ cần mã việc, không cần dán link hay mô tả.

Slug có thể bắt đầu bằng mã ticket, ví dụ `zen-123-session-timeout` hoặc `ops-38-alert-rules` (branch `<user>/fix/zen-123-session-timeout`). Slug lấy mã đầu tiên trong dòng `**Việc Plane:**` của spec/plan hoặc `## Intent` (`zen-<a>-…` hoặc `ops-<a>-…`). `/znf:ship` đọc mã `zen-<n>` hoặc `ops-<n>` trong tên branch, cộng các mã trong dòng `**Việc Plane:**`, để đặt `ZEN-<a>, ZEN-<b>` vào tiêu đề PR; stack nhiều lớp dùng branch `<lớp-1>-<N>` nên mã vẫn nằm trong mọi branch.

Một plan chia thành nhiều SDD task (Task 1, Task 2, ...). Tất cả task đó dùng chung một worktree. Cấp thêm worktree cho từng task vi phạm quy tắc "một repo, một worktree" mà slug tồn tại để giữ. Gọi `zenify wt new` lần nữa với cùng slug trong cùng phiên sẽ bị từ chối, kèm dòng `cd` tới worktree đã mở.

`wt new` cũng đẩy branch lên `origin` (trừ hotfix) để việc hiện là đã bắt đầu. `wt rm`, `wt sweep` và `wt sweep --all` xóa branch remote đó chỉ khi đầu branch remote vẫn là commit mà `wt new` tạo branch ra (chưa ai commit lên đó), nên task chưa làm gì mất luôn branch remote khi bạn dọn tường minh (sau cửa sổ 24 giờ ở đoạn dưới). Phần tự dọn bên trong `wt new` giữ nguyên branch remote.

Sweep, kể cả phần tự dọn bên trong `wt new`, không bao giờ gỡ worktree còn đang làm dở: worktree có thay đổi chưa commit hoặc file chưa track thì được giữ (một lần `git status` lỗi cũng tính là chưa sạch), và worktree chưa có commit nào được giữ trong 24 giờ đầu kể từ lúc tạo branch, vì branch rỗng trùng base nên trông như đã merge. Worktree đã merge và sạch vẫn được gỡ như cũ.

Trên macOS, `wt rm` và `wt sweep` còn xoá thư mục Xcode DerivedData (`~/Library/Developer/Xcode/DerivedData/<App>-<hash>`) mà Xcode tạo cho workspace nằm trong worktree vừa xoá. Mỗi worktree của repo iOS có một thư mục như vậy, nặng vài GB, và Xcode không tự dọn. Thư mục của checkout chính hay worktree khác được giữ nguyên. Không có DerivedData thì lệnh bỏ qua bước này, và lỗi khi xoá chỉ in cảnh báo.

Slug bắt đầu bằng `zen-<n>` hoặc `ops-<n>` (ví dụ `zen-123-login`, `ops-38-login`) thì `wt new` báo cho Plane bằng PAT của bạn (`PLANE_API_KEY`). Backlog và Todo chỉ cho biết việc nằm ngoài hay trong cycle, không cho biết ai giữ, nên kit xử lý hai cột như nhau. Việc `ZEN-<n>` hoặc `OPS-<n>` ở Backlog hoặc Todo mà chưa có ai được giao thì chuyển sang In Progress và thêm bạn vào assignee. Việc ở Backlog hoặc Todo mà chỉ có bạn trong assignee thì chỉ chuyển state; nếu còn người khác cùng trong assignee (watcher hoặc người giữ khác) thì kit không biết ai giữ nên chỉ in cảnh báo, zenie sẽ chuyển khi thấy branch được push. Việc ở Backlog hoặc Todo do người khác giữ, hoặc ở Intake, Done, Cancelled thì chỉ in cảnh báo. Việc đã In Progress trở đi thì không làm gì. Plane lỗi, thiếu PAT hay quá 8 giây không phản hồi cũng chỉ in cảnh báo: worktree vẫn được tạo.

### Variant: chọn kiểu checkout

Repo khai `variants` trong `.claude/worktree.json` thì `wt new` dựng worktree theo một variant. Repo app mobile, chẳng hạn, có thể khai bản `js` ẩn `android/` và `ios/` (tạo nhanh, đủ để sửa code JS) và bản `native` checkout đầy đủ, init submodule rồi chạy `pod install`. Không truyền `--variant` thì lệnh lấy `defaultVariant`; repo không khai gì thì checkout đầy đủ như trước. Phần ẩn đường dẫn chỉ áp dụng cho worktree đó, checkout chính giữ nguyên. Variant có ẩn đường dẫn mà không init submodule nào thì `wt new` đặt `submodule.recurse=false` riêng cho worktree đó: repo bật `submodule.recurse=true` (để pull tự cập nhật submodule ở checkout chính) vẫn `git fetch` được trong worktree mà không báo lỗi "Could not access submodule". Cú pháp các khoá xem ở [`zenify wt new`](/reference/cli/zenify_wt_new).

### Việc Plane của repo: khai project và label

Repo không thuộc project ZEN hoặc OPS khai project Plane của mình trong `.claude/worktree.json`:

```json
{ "plane": { "project": "AI", "labels": { "product": "lumi" } } }
```

`project` là mã project Plane (chữ và số, bắt đầu bằng chữ; kit viết hoa). `labels` là cặp `nhóm: tên`; kit tạo hoặc dùng lại label cha `nhóm` rồi label con `tên` nằm dưới nó, và gắn label con vào việc mới. Không khai `plane` thì mọi thứ giữ như cũ (chỉ ZEN và OPS). Khai sai kiểu (ví dụ `"project": 123`) thì kit bỏ qua cả khối, `wt new` vẫn chạy bình thường, và `zenify plane declared` in lý do vào trường `error`.

Khi đã khai, mã project đó (ví dụ `AI-57`) được nhận như `ZEN` và `OPS`: slug `ai-57-…` và dòng `**Việc Plane:**` đều hợp lệ, và hook In Progress của `wt new` chạy cho slug đó. Muốn đọc nội dung hoặc comment của một việc như `AI-57`, agent dùng `workitem` action `retrieve_by_identifier` rồi `workitem_comment` (`zenify-plane`), giống mọi mã khác ZEN.

Yêu cầu không có mã Plane, repo đã khai project và đã có kế hoạch thay đổi thì `/znf:cook` và `/znf:fix` tự tạo việc bằng `zenify plane auto`, rồi dùng mã vừa tạo cho slug. Lệnh luôn thoát 0 và không in gì ra stdout khi không tạo được (thiếu khai báo, thiếu PAT, Plane lỗi), nên không chặn luồng chính. Nếu Plane từ chối việc vì label thì việc vẫn được tạo, chỉ không có label; mọi lỗi khác (kể cả mất kết nối sau khi gửi) không được gửi lại, tránh tạo việc trùng. Ba lệnh liên quan:

- `zenify plane declared [--repo <path>]`: in JSON `{project, keys, labels, error}` của repo.
- `zenify plane auto "<tiêu đề>" [--description] [--label nhóm/tên] [--repo]`: tạo việc ở project đã khai, in đúng mã.
- `zenify plane create "<tiêu đề>" [--project] [--label nhóm/tên] [--repo]`: tạo việc và in mã kèm URL; repo đã khai project thì mặc định dùng project đó.
- `zenify plane relate <mã> --blocked-by <mã>`: ghi việc nào phải chờ việc nào.

Tham chiếu từng lệnh: [`zenify plane declared`](/reference/cli/zenify_plane_declared), [`zenify plane auto`](/reference/cli/zenify_plane_auto), [`zenify plane relate`](/reference/cli/zenify_plane_relate), [`zenify plane create`](/reference/cli/zenify_plane_create).

## Liên quan

- [Base ref, hotfix base, port block](/concepts/base-ref-and-ports): `--base` lấy từ đâu và vì sao hotfix khác.
- [Ba lớp: binary, plugin, knowledge store](/concepts/three-layers): `wt` là một phần của lớp binary.
- Tham chiếu lệnh: [`zenify wt`](/reference/cli/zenify_wt), [`zenify wt new`](/reference/cli/zenify_wt_new).

## Lưu ý

- `--another` mở worktree thứ hai trong cùng repo. Dùng cho một yêu cầu thật sự tách biệt, không dùng khi chỉ thấy "việc này hơi khác". Lạm dụng cờ này là cách một slug thành nhiều branch trong một ngày.
- Hotfix được miễn quy tắc trên. Base ref của hotfix là base hotfix repo khai (`zenify hotfix baseref`, ví dụ `origin/main`), không phải branch tích hợp, vì production có thể cần sửa ngay giữa lúc bạn đang làm tính năng.
- `zenify wt rm <slug>` từ chối xóa worktree chưa có dấu vết merge, trừ khi thêm `--force`. Bạn có thể gọi thử mà không mất công việc chưa land.
- `.worktrees/` phải nằm trong `.gitignore` đã commit, không nằm trong `.git/info/exclude`. Khai báo cục bộ không đi theo repo, nên đồng nghiệp clone lần đầu sẽ thấy checkout bị bẩn ngay khi chạy `zenify wt new`.

<!-- Nguồn (cho người bảo trì, không hiển thị):
- `internal/plugin/assets/znf/skills/discipline/SKILL.md` §8 (đơn vị slug, `--another`, miễn trừ hotfix, `wt rm` từ chối chưa merge)
- `./zenify wt --help` (danh sách subcommand: `config, ls, new, path, promote, rm, sweep, url, wire`)
-->
