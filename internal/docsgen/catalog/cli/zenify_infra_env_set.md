---
summary: Ghi một hoặc nhiều `KEY=VALUE` vào KV OpenBao `env/<slug>/<repo>` rồi restart các Deployment của repo trong env.
---
## Khi nào dùng

Khi cần thêm hoặc đổi biến `.env` cho app của repo trong một env.

## Kết quả

Lệnh tìm các Deployment của repo trong `env-<slug>` (mỗi app của `infra.json` có `repo` là repo đó: Deployment mà Application con `<key>-<slug>-local` quản lý), rồi đọc tên env của mọi container. Key đã do chart đặt (có trong `env` của container) thì lệnh thoát mã 2, nêu key, Deployment và file `envs/local/<repo>.yaml` của repo helm cần sửa, không ghi gì vào OpenBao. Còn lại lệnh ghi bằng `bao kv patch` (key khác giữ nguyên; giá trị gửi qua stdin), in `set <keys> in openbao env/<slug>/<repo>`, chạy `kubectl rollout restart` từng Deployment rồi chờ `rollout status` tối đa 5 phút mỗi cái. KV chưa có (env chưa deploy) thì lệnh dừng và nhắc deploy. Đối số thiếu `=` hoặc key sai luật thoát mã 2.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--app` | Bắt buộc: repo của biến; phải có app `openbaoEnv: true` trong `infra.json`. |
| `--slug` | Slug của env. Mặc định là worktree hiện tại. |

## Ví dụ

```bash
zenify infra env set FEATURE_X=true LOG_LEVEL=debug --local --app contact-center-be
```
