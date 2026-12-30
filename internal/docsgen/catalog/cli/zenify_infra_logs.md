---
summary: Xem log của một svc trong env local, hoặc của một app trên staging.
---
## Khi nào dùng

Khi cần xem log của `web`, `be`, `hub`... trong một env mà không phải tự nhớ tên deployment hay namespace.

## Kết quả

Lệnh nhận đúng một đối số `<svc>` (tiền tố host của app trong `infra.json`, chỉ app thuộc profile của env). Slug lấy từ `--slug`, không có thì từ worktree hiện tại, ngoài worktree thì `base`. Env không tồn tại thì lệnh dừng và gợi ý `zenify infra ls --local`; `<svc>` không có thì thoát mã 2 và liệt kê svc hợp lệ. Lệnh chạy `kubectl logs` với kubeconfig của k3s; Ctrl-C khi đang `--follow` là kết thúc bình thường.

Ở staging (`--stg` hoặc context `staging`), `<svc>` là tên app. Lệnh chạy `kubectl logs` trên mọi pod có label `app.kubernetes.io/instance=<app><hậu tố instance trong manifest>`, gồm mọi container, có tiền tố pod, lấy 200 dòng cuối (`--tail=200`); `-f` theo dõi tiếp. App không có Deployment nào thì lỗi kèm danh sách app đang có.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Nhắm devbox k3s cục bộ. Không bắt buộc: là mặc định khi context không phải `staging`. |
| `--stg` | Nhắm staging; `<svc>` là tên app. |
| `--kubeconfig` | Chỉ staging: file kubeconfig. |
| `--slug` | Chỉ local: slug của env. Mặc định là worktree hiện tại, ngoài worktree là `base`. |
| `-f`, `--follow` | Theo dõi log liên tục. |

## Ví dụ

```bash
zenify infra logs web --local
zenify infra logs be --local --slug my-feature -f
zenify infra logs shop-api --stg -f
```
