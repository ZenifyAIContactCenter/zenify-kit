---
summary: Liệt kê module bị chạm so với một base ref, kèm lệnh đã resolve, tool cần cài và version; `--json` là định dạng CI đọc.
---
## Khi nào dùng

Trong CI, sau `zenify modules check`, để dựng matrix: mỗi module bị chạm là một job, chạy đúng các `steps` trong output. Kit là nguồn duy nhất của lệnh, CI không tự viết lệnh.

## Kết quả

Lệnh lấy danh sách file đổi bằng `git diff --name-only <base>...HEAD`. Một module bị chạm khi một file đổi khớp `include` của nó, hoặc lockfile của nó đổi. Đổi `.github/modules.json` hoặc file config sinh từ profile thì mọi module đều bị chạm. Manifest không đọc được (thiếu, sai cú pháp JSON, version không hỗ trợ, trường lạ) thì lệnh thoát mã 2. Manifest đọc được nhưng vi phạm nội dung thì lệnh không in plan và thoát mã 1; vi phạm in ra stderr, stdout chỉ chứa plan. `tools` rỗng với profile ratchet; profile strict liệt kê tool đã ghim version.

Với `--json`, stdout có đúng một dòng JSON:

```json
{"version":1,"base":"origin/main","all":false,"allReason":"","modules":[{"name":"app","lang":"python","profile":"python-ratchet","runtime":"3.12","lockfile":"requirements.txt","include":["app/**","tests/**"],"reason":"files","steps":[{"name":"lint","run":"ruff check .","tools":[]}]}]}
```

- `all` là `true` khi manifest hoặc config sinh ra đổi; `allReason` là `manifest` hoặc `profile-config`, rỗng khi `all` là `false`.
- `modules` luôn là mảng, rỗng khi không module nào bị chạm, theo thứ tự trong manifest.
- `reason` của module: `files`, `lockfile` (chỉ lockfile đổi) hoặc `all`.
- `steps` và `tools` luôn là mảng. `runtime` và `lockfile` là chuỗi rỗng khi manifest không khai.

## Lưu ý

Base phải có sẵn trong clone: chạy `git fetch origin` trước, và trong CI checkout với `fetch-depth: 0` để tìm được merge base. Không tìm được thì lệnh thoát mã 2 và nêu cách sửa.

## Ví dụ

```bash
git fetch origin
zenify modules plan --base origin/main --json
```
