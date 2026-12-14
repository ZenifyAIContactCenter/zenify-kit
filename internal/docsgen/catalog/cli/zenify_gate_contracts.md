---
summary: Tra registry hợp đồng của repo khai gate.contracts để biết caller/consumer nào ở repo khác bị ảnh hưởng.
---
## Khi nào dùng

Khi bạn sửa một endpoint HTTP, stream/kênh Redis, enum hoặc biến môi trường mà một repo khai báo hợp đồng của nó bằng file registry (`gate.contracts` trong `.claude/worktree.json`). Skill `/znf:gate` gọi lệnh này trước khi grep caller.

## Kết quả

Mỗi dòng là một mục registry khớp với tài nguyên (không phân biệt hoa thường, tên tham số `{x}` trong path bị bỏ qua), cùng mọi repo ở đầu bên kia: caller của endpoint, producer và consumer của stream, các bản sao của enum, nơi đọc biến môi trường. Mục có trong registry nhưng chưa có caller vẫn hiện. Registry khai báo mà không đọc được là lỗi, không phải kết quả rỗng.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--workspace` | Thư mục workspace. Mặc định thư mục hiện tại. |
| `--registry` | Đọc file registry này thay vì các repo khai `gate.contracts` (dùng bản trong worktree đang sửa). |
| `--json` | In JSON. |

## Ví dụ

```bash
zenify gate contracts /api/v1/references/resolve --workspace ~/WorkingSpace/zenify
zenify gate contracts zenify:knowledge:done
```
