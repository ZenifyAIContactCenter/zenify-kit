---
summary: Xoá key khỏi KV OpenBao `env/<slug>/<repo>` rồi restart các Deployment của repo trong env.
---
## Khi nào dùng

Khi một biến `.env` đặt bằng `zenify infra env set` không còn cần.

## Kết quả

Key không có trong KV thì lệnh in `<KEY> is not set in openbao env/<slug>/<repo>` và không coi là lỗi. Các key có thật bị xoá (bằng một `bao kv patch`, key khác giữ nguyên), lệnh in `unset <keys> in openbao env/<slug>/<repo>` rồi restart và chờ các Deployment của repo như `set`. Env không chạy Deployment nào của repo thì key vẫn bị xoá, lệnh in `restart skipped: ...` và thoát 0. Restart lỗi thì chạy lệnh `kubectl rollout restart` in trong lỗi: chạy lại `unset` không restart, vì key đã bị xoá. Không key nào bị xoá thì không ghi và không restart. KV chưa có (env chưa deploy) thì lệnh dừng và nhắc deploy. Key sai luật hoặc `ZNF_ENV` thoát mã 2.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--app` | Bắt buộc: repo của biến; phải có app `openbaoEnv: true` trong `infra.json`. |
| `--slug` | Slug của env. Mặc định là worktree hiện tại. |

## Ví dụ

```bash
zenify infra env unset FEATURE_X --local --app shop-api --slug my-feature
```
