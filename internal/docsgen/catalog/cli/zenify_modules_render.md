---
summary: Sinh lại file config của từng module từ profile và exceptions trong manifest.
---
## Khi nào dùng

Sau khi sửa `.github/modules.json` (thêm module, đổi `exceptions`), hoặc khi `modules check` báo config sinh ra bị sửa tay hoặc thiếu. Đừng sửa file sinh ra bằng tay: lần check sau sẽ báo lệch.

## Kết quả

Lệnh render từng module có profile, ghi file vào repo và in mỗi file đã ghi. File đã khớp thì giữ nguyên. Manifest sai (profile không có, ngoại lệ quá hạn...) thì lệnh không ghi gì và thoát mã 1.

## Ví dụ

```bash
zenify modules render
zenify modules check
```
