---
summary: Ghi một part Figma agent vừa lấy vào cache của node.
---
## Khi nào dùng

Sau khi agent lấy xong một part qua Figma MCP và lưu ra file tạm, chạy lệnh này để đưa file đó vào cache.

## Kết quả

Thành công in một dòng `recorded <part> <thư mục>`. Thiếu `--part` hoặc `--from`, part lạ hoặc link không hợp lệ (kể cả node instance/text có `node-id` bắt đầu bằng `I`, `T` hoặc chứa `;`) thoát với mã 2; lỗi khi ghi thoát với mã 1.

File `--from` phải là file thường (không phải symlink, không phải thư mục) nằm trong thư mục tạm (`$TMPDIR` hoặc `/tmp`), tối đa 20 MiB, và nội dung phải khớp part:

- `metadata`: ký tự đầu tiên (bỏ khoảng trắng) là `<`.
- `screenshot`: ảnh PNG.
- `variables`: JSON hợp lệ.
- `design-context`: văn bản UTF-8; mọi URL asset `figma.com/api/mcp/asset/` bị thay bằng `<figma-asset-url-removed>` trước khi ghi vì URL này hết hạn nhanh.

File cache và `manifest.json` được ghi với quyền 0600, thư mục 0700. Hai lệnh `record` chạy cùng lúc trên một node không làm mất part của nhau. `manifest.json` hỏng được coi như cache trống và được ghi lại.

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
