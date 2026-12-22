---
summary: Ghi một hoặc nhiều `KEY=VALUE` vào KV OpenBao `env/<slug>/<repo>` rồi restart các Deployment của repo trong env.
---
## Khi nào dùng

Khi cần thêm hoặc đổi biến `.env` cho app của repo trong một env.

## Kết quả

Lệnh tìm các Deployment của repo trong `env-<slug>` (mỗi app của `infra.json` có `repo` là repo đó: Deployment mà Application con `<key>-<slug>-local` quản lý), rồi đọc tên env của mọi container. Key đã do chart đặt (có trong `env` của container) thì lệnh thoát mã 2, nêu key, Deployment và file `envs/local/<repo>.yaml` của repo helm cần sửa, không ghi gì vào OpenBao. Còn lại lệnh ghi bằng `bao kv patch` (key khác giữ nguyên; giá trị gửi qua stdin), in `set <keys> in openbao env/<slug>/<repo>`, chạy `kubectl rollout restart` từng Deployment rồi chờ rollout, tối đa 5 phút cho tất cả. Restart lỗi hoặc quá giờ thì lỗi nói rõ giá trị đã ghi vào OpenBao, chỉ còn thiếu restart, kèm lệnh `kubectl rollout restart` để chạy tay. Env không chạy Deployment nào của repo thì lệnh dừng trước khi ghi và nhắc `zenify infra deploy --local --slug <slug>` (`zenify infra up --local` với `base`); KV chưa có cũng dừng và nhắc deploy. Đối số thiếu `=`, key sai luật, key `ZNF_ENV`, giá trị có xuống dòng, có khoảng trắng ở đầu hay cuối, hoặc chứa cả `'` lẫn `#` (dotenv không đọc lại đúng) thoát mã 2; lỗi không in giá trị.

Giá trị gõ trên dòng lệnh hiện trong shell history và danh sách process của máy: đừng dùng secret thật.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--app` | Bắt buộc: repo của biến; phải có app `openbaoEnv: true` trong `infra.json`. |
| `--slug` | Slug của env. Mặc định là worktree hiện tại. |

## Ví dụ

```bash
zenify infra env set FEATURE_X=true LOG_LEVEL=debug --local --app shop-api
```
