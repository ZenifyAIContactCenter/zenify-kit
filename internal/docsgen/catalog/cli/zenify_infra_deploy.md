---
summary: Deploy worktree hiện tại lên một env riêng `env-<slug>` trên devbox k3s cục bộ, build image từ code trong worktree.
---
## Khi nào dùng

Khi bạn đang làm trong một worktree (`repos/<repo>/.worktrees/<slug>`) và muốn thử code đó trên stack thật mà không đụng env `base`. Mỗi worktree có một env riêng, host dạng `<svc>-<slug>.<domain>`. Cần devbox đã dựng bằng `zenify infra up --local`.

## Kết quả

Slug lấy từ `--slug`, không có thì từ worktree mà thư mục hiện tại đang nằm trong; ngoài worktree mà không có `--slug` thì lệnh thoát mã 2 (`not in a worktree: pass --slug`). Slug không hợp lệ, hoặc là `base` (dành riêng cho `zenify infra up --local`), cũng thoát mã 2.

Với mỗi image, nguồn được chọn theo ba nhánh:

1. Repo có worktree cùng slug: build từ worktree đó (nguồn `worktree`).
2. Image phụ thuộc slug (ví dụ web, có `envArgs` dùng `slug`/`domain`): build lại cho env này từ base ref (nguồn `base`), vì host nằm trong bundle.
3. Còn lại: dùng lại tag đang chạy ở env `base` (nguồn `base`, không build). `--refresh-base` bắt buộc build lại các repo không có worktree từ base ref mới nhất thay vì dùng lại tag.

Mọi image được build xong rồi mới apply: một image lỗi thì lệnh dừng và in `nothing was applied`, env không bị đổi. Lệnh giữ khoá `~/.zenify/infra/infra.lock`; có `zenify infra up`/`down`/`rm --apply` khác đang chạy thì dừng. Số env bị chặn bởi `maxEnvs` (xem `zenify infra config --local --max-envs`): đủ số mà slug này chưa có env thì lệnh dừng trước khi build và gợi ý xoá bớt hoặc nâng giới hạn. Deploy lại env đã có thì không tính thêm.

Profile (`core` hoặc `full`) lấy theo thứ tự: `--profile`, profile đã lưu ở env (annotation `zenify.dev/profile` trên Application gốc `env-<slug>`), rồi `core`. `deploy` không bao giờ ghi `state.json` và không đụng env `base`.

Xong lệnh in `ready:` kèm URL các app và dòng `seed login:` (email, tenant domain, mật khẩu). Với `--json`, stdout chỉ có một object `{slug, namespace, profile, urls, images:{<repo>:{tag,source}}, login:{email,domain}, status, error}`; `status` là `ready` hoặc `failed` (kèm `error`), các bước in ra stderr.

Laptop chưa tự có `/etc/hosts` cho env mới (sẽ có ở lát sau); trên devbox thì DNS đã phân giải sẵn mọi host dưới `<domain>`.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--slug` | Slug của env. Mặc định là worktree mà thư mục hiện tại nằm trong. `base` bị từ chối. |
| `--profile` | `core` hoặc `full`: bộ app của env. Mặc định là profile đã lưu của env, chưa có thì `core`. Giá trị khác thoát mã 2. |
| `--refresh-base` | Build lại repo không có worktree từ base ref mới nhất thay vì dùng lại tag đang chạy. |
| `--chart-ref` | Ref của repo helm cho chart env. Mặc định là `chartRef` trong config, không có thì ref của platform đang chạy, không có nữa thì `main`. |
| `--json` | In một báo cáo JSON ra stdout (các bước ra stderr). |
| `--verbose` | In mọi dòng log build ra màn hình (file log luôn có đủ). |

## Ví dụ

```bash
cd repos/contact-center-web/.worktrees/my-feature
zenify infra deploy --local
zenify infra deploy --local --slug my-feature --profile full --json
```
