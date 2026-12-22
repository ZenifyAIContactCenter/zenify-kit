---
summary: Gỡ seat của máy này; job đang chờ hoặc đang chạy của máy quay về đường thường.
---
## Khi nào dùng

Khi bỏ dùng máy này làm seat. Zenie không còn biết seat này (đã xoá phía server) thì lệnh vẫn xoá file credential local.

## Kết quả

In `unregistered <machine_id>` và xoá `~/.zenify/agent/machine.json`. Máy chưa đăng ký thì thoát mã 2.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định không có; overlay không đổi `broker:`. |

## Ví dụ

```bash
zenify agent unregister
```
