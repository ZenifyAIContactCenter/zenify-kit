---
summary: Xoá biến khỏi OpenBao (env local hoặc staging) rồi restart các Deployment của app.
---
## Khi nào dùng

Khi một biến `.env` đặt bằng `zenify infra env set` không còn cần.

## Kết quả

Key không có trong KV thì lệnh in `<KEY> is not set in openbao env/<slug>/<repo>` và không coi là lỗi. Các key có thật bị xoá (bằng một `bao kv patch`, key khác giữ nguyên), lệnh in `unset <keys> in openbao env/<slug>/<repo>` rồi restart và chờ các Deployment của repo như `set`. Env không chạy Deployment nào của repo thì key vẫn bị xoá, lệnh in `restart skipped: ...` và thoát 0. Restart lỗi thì chạy lệnh `kubectl rollout restart` in trong lỗi: chạy lại `unset` không restart, vì key đã bị xoá. Không key nào bị xoá thì không ghi và không restart. KV chưa có (env chưa deploy) thì lệnh dừng và nhắc deploy. Key sai luật hoặc `ZNF_ENV` thoát mã 2.

Ở staging, lệnh in từng key `remove` hoặc `unchanged` cùng các Deployment sẽ restart, hỏi `y/N` (hoặc cần `--yes`), ghi kèm check-and-set rồi restart như `env set`. Không key nào có thật thì in `nothing to change`. Path chứa file config bị từ chối: sửa bằng `zenify infra ui`.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Nhắm devbox k3s cục bộ. Không bắt buộc: là mặc định khi context không phải `staging`. |
| `--stg` | Nhắm staging. |
| `--app` | Bắt buộc. Local: repo của biến, phải có app `openbaoEnv: true` trong `infra.json`. Staging: tên app. |
| `--slug` | Chỉ local: slug của env. Mặc định là worktree hiện tại. |
| `--kubeconfig` | Chỉ staging: file kubeconfig. |
| `--kv` | Chỉ staging: tên KV path khi khác tên app. Mặc định bằng `--app`. |
| `--field` | Chỉ staging: field chứa cả file `.env`. Mặc định `.env`. |
| `--yes` | Chỉ staging: ghi luôn, không hỏi `y/N`. |
| `--no-restart` | Chỉ staging: ghi KV mà không restart Deployment. |
| `--timeout` | Chỉ staging: thời gian chờ rollout cho mỗi Deployment. Mặc định `10m`. |

## Ví dụ

```bash
zenify infra env unset FEATURE_X --local --app shop-api --slug my-feature
zenify infra env unset FEATURE_X --stg --app shop-api
```
