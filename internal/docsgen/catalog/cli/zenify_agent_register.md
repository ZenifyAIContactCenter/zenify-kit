---
summary: Đăng ký máy này làm seat cá nhân (tối đa 3 máy mỗi login GitHub).
---
## Khi nào dùng

Một lần cho mỗi máy, trước khi chạy daemon. Login GitHub của bạn phải đã gắn với một người đang hoạt động trong Zenie (nhắn Zenie trên Telegram nếu chưa). Máy đã đăng ký thì lệnh từ chối và bảo chạy `zenify agent unregister` trước.

## Kết quả

In `registered "<tên>" as <machine_id>`. Secret chỉ được ghi vào `~/.zenify/agent/machine.json`, không in ra màn hình hay log. Đã đủ 3 máy thì zenie trả lỗi `seat_limit` và không ghi file nào.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--name` | Tên máy hiện trong Zenie. Mặc định là hostname. |
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định không có; overlay không đổi `broker:`. |

## Ví dụ

```bash
zenify agent register --name laptop-son
```
