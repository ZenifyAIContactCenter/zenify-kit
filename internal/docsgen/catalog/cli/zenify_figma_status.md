---
summary: Báo cache Figma của từng link: miss, partial hoặc hit.
---
## Khi nào dùng

Trước khi gọi Figma MCP cho một node, chạy lệnh này để biết part nào đã có trong cache và khỏi lấy lại.

## Kết quả

Mỗi link một dòng: link, trạng thái, `deep`, ngày lấy mới nhất, thư mục cache.
- `hit`: có cả `metadata` và `screenshot`.
- `partial`: có ít nhất một part nhưng chưa đủ `hit`.
- `miss`: chưa có gì.
- `deep` là true khi có thêm `variables` và `design-context`.

Link lỗi (không phải `figma.com/design` hoặc thiếu `node-id`) in dòng lỗi cho link đó; sau khi xử lý hết, lệnh thoát với mã 2 nếu có link lỗi. Không truyền link nào cũng thoát 2.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--json` | In mảng JSON thay vì bảng; link lỗi thành object `{"link", "error"}`. |

## Ví dụ

```bash
zenify figma status --json "https://www.figma.com/design/AbC123/Name?node-id=1-2"
```
