---
summary: Nhận job trở lại sau `zenify agent pause`.
---
## Khi nào dùng

Sau khi đã `pause` và muốn zenie giao job về máy lại.

## Kết quả

In `resumed`. Máy chưa đăng ký thì thoát mã 2.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--manifest` | File manifest có `broker:` quyết định broker. Mặc định là manifest nhúng sẵn trong binary, không bao giờ là file trong thư mục hiện tại. |
| `--overlay` | File overlay cá nhân. Mặc định không có; overlay không đổi `broker:`. |

## Ví dụ

```bash
zenify agent resume
```
