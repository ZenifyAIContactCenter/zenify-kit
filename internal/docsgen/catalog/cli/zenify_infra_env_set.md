---
summary: Ghi một hoặc nhiều biến vào OpenBao (env local hoặc staging) rồi restart các Deployment của app.
---
## Khi nào dùng

Khi cần thêm hoặc đổi biến `.env` cho app, trên devbox hoặc trên staging.

## Kết quả

### Local

Lệnh tìm các Deployment của repo trong `env-<slug>` (mỗi app của `infra.json` có `repo` là repo đó: Deployment mà Application con `<key>-<slug>-local` quản lý), rồi đọc tên env của mọi container. Key đã do chart đặt (có trong `env` của container) thì lệnh thoát mã 2, nêu key, Deployment và file `envs/local/<repo>.yaml` của repo helm cần sửa, không ghi gì vào OpenBao. Còn lại lệnh ghi bằng `bao kv patch` (key khác giữ nguyên; giá trị gửi qua stdin), in `set <keys> in openbao env/<slug>/<repo>`, chạy `kubectl rollout restart` từng Deployment rồi chờ rollout, tối đa 5 phút cho tất cả. Restart lỗi hoặc quá giờ thì lỗi nói rõ giá trị đã ghi vào OpenBao, chỉ còn thiếu restart, kèm lệnh `kubectl rollout restart` để chạy tay. Env không chạy Deployment nào của repo thì lệnh dừng trước khi ghi và nhắc `zenify infra deploy --local --slug <slug>` (`zenify infra up --local` với `base`); KV chưa có cũng dừng và nhắc deploy. `KEY` không có `=` khi không có terminal, đối số không phải tên key hợp lệ, key sai luật, key `ZNF_ENV`, giá trị có xuống dòng, có khoảng trắng ở đầu hay cuối, hoặc chứa cả `'` lẫn `#` (dotenv không đọc lại đúng) thoát mã 2; lỗi không in giá trị.

### Nhập giá trị

Mỗi đối số có một trong ba dạng, dùng được cho cả local và staging:

- `KEY=value`: giá trị nằm trên dòng lệnh, nên hiện trong shell history và danh sách process. Không dùng cho secret.
- `KEY`: lệnh hỏi giá trị, không hiện ký tự, và hỏi lại một lần; hai lần khác nhau hoặc để trống thì không ghi. Cần terminal.
- `KEY=-`: đọc giá trị từ stdin tới hết, bỏ một ký tự xuống dòng cuối. Mỗi lệnh chỉ một đối số dạng này, và stdin phải được pipe vào. Ở staging phải kèm `--yes` vì stdin không còn dùng để trả lời câu hỏi xác nhận.

### Staging

Lệnh đọc path của app, in app, path, field và từng key `add`, `change` hoặc `unchanged` (giá trị luôn là `***`), cùng các Deployment sẽ restart, rồi hỏi `Apply to staging? [y/N]`. Trả lời khác `y`/`yes` thì không ghi và thoát 0. Không có terminal thì cần `--yes`. Không có gì thay đổi thì in `nothing to change` và không restart. Ghi kèm check-and-set: nếu người khác vừa sửa path, lệnh báo `changed since it was read; run the command again` và không ghi, không restart. Sau khi ghi, mọi Deployment có label `app.kubernetes.io/instance=<app><hậu tố instance trong manifest>` được restart và chờ rollout; một cái lỗi thì lệnh thoát khác 0, giá trị vẫn đã ghi, và lỗi kèm lệnh restart tay.

Path có thể lưu mỗi biến một field, cả file `.env` trong một field, hoặc file config (bị từ chối, sửa bằng `zenify infra ui`), xem [Env staging](/guides/staging-env). Giá trị nhiều dòng bị từ chối.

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
zenify infra env set FEATURE_X=true LOG_LEVEL=debug --local --app shop-api
zenify infra env set API_KEY --stg --app shop-api
printf '%s' "$NEW_VALUE" | zenify infra env set API_KEY=- --stg --app shop-api --yes
```
