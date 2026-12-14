---
summary: In lệnh lint/test/type mà repo khai trong worktree.json và áp cho các file đã đổi.
---
## Khi nào dùng

Khi ship hoặc `/fix` cần chạy kiểm tra tĩnh của repo. Repo khai lệnh của mình trong `checks` của `.claude/worktree.json`, skill chạy đúng các lệnh đó thay vì đoán `pm run lint` (chỉ hợp repo Node).

## Khai báo

```json
"checks": [
  {"name": "lint", "run": "ruff check .", "paths": ["**/*.py"]},
  {"name": "test", "run": "pytest tests/unit"}
]
```

`name` là chữ thường, số, `-` hoặc `_`, không trùng nhau. `run` là lệnh chạy từ gốc repo. `paths` là glob tính từ gốc repo (`**` đi qua nhiều thư mục); bỏ trống thì check áp cho mọi thay đổi. Khai sai thì lệnh báo lỗi và thoát 1, không âm thầm lùi về cách đoán.

## Kết quả

Mỗi check áp cho file đã đổi (so với `zenify wt base`, kèm file chưa theo dõi) in một dòng `<name><TAB><run>`. Stdout rỗng, thoát 0: repo có khai nhưng không check nào phủ các file đã đổi. Thoát 3: repo không khai `checks`, skill lùi về cách cũ.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--base` | Ref để so (mặc định `zenify wt base`). |
| `--all` | In mọi check đã khai, bỏ qua file đã đổi. |

## Ví dụ

```bash
zenify wt checks | while IFS=$'\t' read -r name run; do echo "== $name"; sh -c "$run"; done
```
