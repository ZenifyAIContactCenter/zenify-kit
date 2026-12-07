---
summary: Xem log của một svc trong env (mặc định env của worktree hiện tại, ngoài worktree là `base`).
---
## Khi nào dùng

Khi cần xem log của `web`, `be`, `hub`... trong một env mà không phải tự nhớ tên deployment hay namespace.

## Kết quả

Lệnh nhận đúng một đối số `<svc>` (tiền tố host của app trong `infra.json`, chỉ app thuộc profile của env). Slug lấy từ `--slug`, không có thì từ worktree hiện tại, ngoài worktree thì `base`. Env không tồn tại thì lệnh dừng và gợi ý `zenify infra ls --local`; `<svc>` không có thì thoát mã 2 và liệt kê svc hợp lệ. Lệnh chạy `kubectl logs` với kubeconfig của k3s; Ctrl-C khi đang `--follow` là kết thúc bình thường.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--slug` | Slug của env. Mặc định là worktree hiện tại, ngoài worktree là `base`. |
| `-f`, `--follow` | Theo dõi log liên tục. |

## Ví dụ

```bash
zenify infra logs web --local
zenify infra logs be --local --slug my-feature -f
```
