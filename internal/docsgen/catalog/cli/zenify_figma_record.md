---
summary: Ghi một part Figma agent vừa lấy vào cache của node.
---
## Khi nào dùng

Sau khi agent lấy xong một part qua Figma MCP và lưu ra file tạm, chạy lệnh này để đưa file đó vào cache.

## Kết quả

Thành công in một dòng `recorded <part> <thư mục>`. Part gồm `metadata`, `screenshot` (phải là PNG), `variables`, `design-context`. Thiếu `--part` hoặc `--from`, part lạ hoặc link không hợp lệ thoát với mã 2; lỗi khi ghi (file không đọc được, rỗng, screenshot không phải PNG) thoát với mã 1.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--part` | Part cần ghi. Bắt buộc. |
| `--from` | File chứa dữ liệu đã lấy. Bắt buộc. |
| `--account` | Tài khoản Figma đã lấy dữ liệu. Tuỳ chọn; để trống thì giữ giá trị đã ghi. |

## Ví dụ

```bash
zenify figma record "https://www.figma.com/design/AbC123/Name?node-id=1-2" --part metadata --from "$TMPDIR/meta.xml"
```
