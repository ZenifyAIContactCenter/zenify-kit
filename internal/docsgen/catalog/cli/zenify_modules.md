---
summary: Nhóm lệnh kiểm tra module của một repo theo `.github/modules.json`: mọi file code thuộc đúng một module, mỗi module có profile của kit.
---
## Khi nào dùng

Repo khai module của nó trong `.github/modules.json`. CI chạy `modules check` để chặn code nằm ngoài mọi module, và `modules plan` để biết module nào bị chạm và phải chạy lệnh gì. Agent chạy `modules check` trước khi push.

## Manifest

```json
{
  "version": 1,
  "nonCode": ["docs/**", "**/*.md"],
  "staticAssets": ["app/static/**"],
  "modules": [
    {
      "name": "app",
      "include": ["app/**", "tests/**"],
      "lang": "python",
      "profile": "python-ratchet",
      "runtime": "3.12",
      "lockfile": "requirements.txt",
      "commands": {"lint": "ruff check .", "test": "pytest"}
    },
    {
      "name": "svc",
      "include": ["svc/**"],
      "lang": "go",
      "profile": "go-strict",
      "lockfile": "svc/go.sum",
      "exceptions": [{"rule": "mnd", "reason": "hằng số trong parser cũ", "expires": "2027-06-30"}]
    }
  ]
}
```

- `nonCode`: glob của file không phải code. Kit còn có sẵn danh sách asset (ảnh, font, pdf, xlsx, csv, lockfile, `.gitignore`...) nên không cần khai.
- `staticAssets`: glob của file web viết tay, phục vụ nguyên trạng, không build (không `package.json`): chỉ đuôi `.js .mjs .cjs .css .html .htm`. Không thuộc module nào, không chạy lint. File khớp glob này mà có đuôi khác (`.py`, `.ts`...) hoặc cũng nằm trong `include` của một module đều lỗi; file `.js` ngoài cả module lẫn `staticAssets` vẫn lỗi như cũ. Key bỏ trống thì không ghi ra manifest.
- `include`: glob tính từ gốc repo. `**` khớp nhiều thư mục; `app/**` là mọi file dưới `app/`.
- `profile`: `<lang>-strict` hoặc `<lang>-ratchet`. Module `*-strict` lấy lệnh từ kit và không được ghi `commands`. Module `*-ratchet` khai `commands` (`lint`, `type`, `test`) và không được ghi `exceptions`.
- `exceptions`: chỉ cho module `*-strict`; mỗi dòng cần `rule`, `reason` và `expires` (ngày ISO). Quá hạn thì `modules check` báo lỗi.

## Mã thoát

| Mã | Nghĩa |
|---|---|
| 0 | Sạch. |
| 1 | Có vi phạm. Mỗi vi phạm nêu cách sửa. |
| 2 | Lỗi đầu vào: không phải repo git, thiếu hoặc sai manifest, thiếu `--base`, ref không tồn tại. |

## Lưu ý

Manifest và config sinh từ profile là gate của CI. Để review coi một thay đổi ở đó là thay đổi gate, repo phải tự đưa `.github/modules.json` và các file sinh ra vào nhóm `ci-gate` của `.github/risk-paths.json`: các lệnh module không tạo hay bảo đảm điều đó. Catalog profile đi kèm bản kit này sinh config và có bước cho profile `*-strict` (xem [Module strict và profile](/guides/strict-modules)), nên `modules plan` trả các bước đó cho module strict; module `*-ratchet` chạy đúng các `commands` đã khai.
