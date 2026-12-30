---
title: Env staging
---

# Env staging

Trang này dành cho dev cần xem, sửa biến môi trường của app trên staging. Cấu hình app staging nằm trong OpenBao; kit tự port-forward, đăng nhập, ghi và restart, không cần gõ chuỗi lệnh `kubectl` tay. Quy trình nền xem runbook OpenBao staging trong repo infrastructure (`docs/runbooks/openbao-staging-config.md`).

## Chuẩn bị

- Có `kubectl` trên `PATH`.
- Chép file kubeconfig staging được cấp cho bạn vào `~/.zenify/staging.kubeconfig` (nếu đổi zenify home thì là `<zenify home>/staging.kubeconfig`), rồi `chmod 600`.

Kit chọn kubeconfig theo thứ tự: cờ `--kubeconfig`, biến `ZENIFY_STAGING_KUBECONFIG`, rồi `~/.zenify/staging.kubeconfig`. Nguồn nào đã chỉ định mà file không đọc được thì lệnh báo lỗi, không thử nguồn sau. Kit không bao giờ dùng `~/.kube/config`.

## Chọn context

```bash
zenify infra context staging   # các lệnh sau chạy trên staging
zenify infra context           # in context hiện tại
zenify infra context local     # quay về devbox
```

Context chỉ áp cho `infra env ls|set|unset`, `infra ui` và `infra logs`; mọi lệnh `infra` khác vẫn chỉ làm việc với devbox. Cờ `--local` hoặc `--stg` trên từng lệnh thắng context. Ở staging, `env`, `ui` và `logs` in `context: staging` ra stderr.

Các ví dụ dưới đây giả định context đang là `staging`.

## Đăng nhập

Lần đầu `env` cần tới OpenBao, lệnh hỏi mật khẩu của user `dev` (không hiện ký tự) rồi lưu token vào `~/.zenify/openbao-staging.token` (quyền 0600). Token dùng được trong thời hạn TTL của user trên OpenBao; khi bị từ chối, lệnh hỏi lại mật khẩu một lần. Không có terminal mà cần đăng nhập thì lệnh báo lỗi: chạy một lần trong terminal trước.

## Ba kiểu dữ liệu

Mỗi app có một path KV, mặc định cùng tên app. Kit nhận ra kiểu từ dữ liệu:

| Kiểu | Trong OpenBao | CLI |
|---|---|---|
| Từng biến | mỗi biến là một field | `set`, `unset` sửa field; field khác (ví dụ file) được giữ nguyên |
| Cả file `.env` | một field chứa cả file, mặc định tên `.env` | sửa mọi dòng `KEY=` (comment cuối dòng đó bị bỏ), giữ nguyên các dòng khác và thứ tự; field tên khác thì dùng `--field`, ví dụ `--field .env.wf` |
| File config | mỗi field là một file | bị từ chối: sửa bằng `zenify infra ui` |

Path có tên khác tên app thì thêm `--kv`, ví dụ `--app email-gateway --kv email-gateway-env`: `--app` dùng để tìm Deployment, `--kv` để tìm path. Kit không tạo path mới.

## Xem biến

```bash
zenify infra env ls --app shop-api
zenify infra env ls --app shop-api --json
zenify infra env ls --app shop-api --field .env.wf
```

Giá trị luôn ẩn `***` trừ khi có `--reveal`. `--reveal` in secret thật ra màn hình, đừng dùng khi đang chia sẻ màn hình hay trong phiên agent.

## Sửa biến

```bash
zenify infra env set LOG_LEVEL=debug --app shop-api      # giá trị trên dòng lệnh
zenify infra env set API_KEY --app shop-api              # hỏi ẩn, nhập hai lần
printf '%s' "$NEW_VALUE" | zenify infra env set API_KEY=- --app shop-api --yes   # đọc từ stdin
zenify infra env unset LOG_LEVEL --app shop-api
```

Secret thì dùng `KEY` hoặc `KEY=-`, vì `KEY=value` hiện trong shell history và danh sách process.

Trước khi ghi, lệnh in những gì sẽ đổi (giá trị luôn là `***`):

```text
app: shop-api
path: env/staging/shop-api
field: .env
  change LOG_LEVEL = ***
restart: <các Deployment của app>
Apply to staging? [y/N]
```

Trả lời khác `y`/`yes` thì không ghi gì. `--yes` bỏ câu hỏi, dùng cho script; không có terminal thì bắt buộc, và `KEY=-` luôn cần `--yes`. Path kiểu từng biến in `kind: per-key` thay cho dòng `field`.

Sau khi ghi, lệnh restart mọi Deployment có label `app.kubernetes.io/instance=<app><hậu tố instance trong manifest>` và chờ rollout từng cái (`--timeout`, mặc định `10m`). `--no-restart` chỉ ghi KV; app chưa nhận giá trị mới cho tới khi được restart.

### Khi lệnh từ chối

- **`changed since it was read; run the command again`:** có người vừa sửa cùng path. Không có gì được ghi; chạy lại lệnh để đọc bản mới.
- **Giá trị nhiều dòng:** kit không sửa giá trị nhiều dòng; file `.env` đang chứa một giá trị như vậy, kể cả ở key khác, cũng bị từ chối. Dùng `zenify infra ui`.
- **Dấu `'`:** giá trị có dấu `'` không ghi được vào file `.env` qua CLI; dùng UI. Giá trị có khoảng trắng ở đầu hay cuối cũng bị từ chối.
- **Rollout lỗi:** giá trị đã ghi rồi; xử lý nguyên nhân rồi chạy lệnh `kubectl rollout restart` in trong lỗi.

Ghi nhầm giá trị thì mở UI, khôi phục phiên bản trước của path, rồi restart app.

## Xem log

```bash
zenify infra logs shop-api        # 200 dòng cuối của mọi pod và container
zenify infra logs shop-api -f     # theo dõi tiếp
```

## Mở UI OpenBao

```bash
zenify infra ui
```

Lệnh port-forward, in URL và mở trình duyệt; đăng nhập bằng Userpass, user `dev`. Ctrl-C để đóng. `--port` chọn cổng local, `--no-open` không mở trình duyệt. Chạy lệnh trên máy từ xa thì mở đường hầm từ laptop bằng lệnh gợi ý được in ra: `ssh -L <port>:127.0.0.1:<port> <host>`.

Xong việc thì quay về devbox: `zenify infra context local`.
