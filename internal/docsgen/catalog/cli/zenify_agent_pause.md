---
summary: Tạm dừng nhận job cho máy này mà không gỡ đăng ký.
---
## Khi nào dùng

Khi bạn không muốn zenie giao job về máy (đang dùng quota Claude cho việc khác, sắp tắt máy).

## Kết quả

In xác nhận; zenie không giao job mới về máy cho tới khi chạy `zenify agent resume`. Máy chưa đăng ký thì thoát mã 2.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định không có; overlay không đổi `broker:`. |

## Ví dụ

```bash
zenify agent pause
```
