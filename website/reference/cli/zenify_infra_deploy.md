---
title: zenify infra deploy
---

[Lệnh CLI](/reference/cli/) / `zenify infra deploy`

# `zenify infra deploy`

Deploy worktree hiện tại lên một env riêng `env-<slug>` trên devbox k3s cục bộ, build image từ code trong worktree.

## Cú pháp

```text
zenify infra deploy [flags]
```

## Khi nào dùng

Khi bạn đang làm trong một worktree (`repos/<repo>/.worktrees/<slug>`) và muốn thử code đó trên stack thật mà không đụng env `base`. Mỗi worktree có một env riêng, host dạng `<svc>-<slug>.<domain>`. Cần devbox đã dựng bằng `zenify infra up --local`.

## Kết quả

Slug lấy từ `--slug`, không có thì từ worktree mà thư mục hiện tại đang nằm trong; ngoài worktree mà không có `--slug` thì lệnh thoát mã 2 (`not in a worktree: pass --slug`). Slug không hợp lệ, hoặc là `base` (dành riêng cho `zenify infra up --local`), cũng thoát mã 2.

Với mỗi image, nguồn được chọn theo thứ tự sau:

1. Image gốc có `tag` cố định (mục `builds[]` có `tag`): build từ base ref, bỏ qua khi tag đã có, kể cả khi repo có worktree.
2. Repo có `.worktrees/<slug>`: build từ worktree (gồm cả thay đổi chưa commit và file untracked).
3. Image phụ thuộc slug (build arg khác của `base`, ví dụ web với `PREVIEW_SLUG`): dùng lại tag env này đã deploy; lần deploy đầu hoặc có `--refresh-base` thì build từ `origin/<baseRef>` mới nhất.
4. Còn lại: dùng tag của chính env này; chưa có thì dùng tag mà env `base` đang chạy; chưa có nữa thì build từ `origin/<baseRef>`.

Mọi image được build xong rồi mới apply: một image lỗi thì lệnh dừng và in `nothing was applied`, env không bị đổi. Lệnh giữ khoá `~/.zenify/infra/infra.lock`; có `zenify infra up`/`down`/`rm --apply` khác đang chạy thì dừng. Số env bị chặn bởi `maxEnvs` (xem `zenify infra config --local --max-envs`): đủ số mà slug này chưa có env thì lệnh dừng trước khi build và gợi ý xoá bớt hoặc nâng giới hạn. Deploy lại env đã có thì không tính thêm.

Profile (`core` hoặc `full`) lấy theo thứ tự: `--profile`, profile đã lưu ở env (annotation `zenify.dev/profile` trên Application gốc `env-<slug>`), rồi `core`. `deploy` không bao giờ ghi `state.json` và không đụng env `base`.

Xong lệnh in `ready:` kèm URL các app và dòng `seed login:` (email, tenant domain, mật khẩu).

Sau đó lệnh tạo tài khoản E2E cho mọi role (`administrator`, `supervisor`, `team_leader`, `agent`, `sale`, `sale_team_leader`) và ghi file `~/.zenify/infra/envs/<slug>/accounts.json` (quyền `0600`, thư mục `0700`), in dòng `accounts: <path>`. File có dạng `{<role>:{domain,email,password}}`, đúng định dạng `ZNF_E2E_ACCOUNTS_FILE` của `zenify e2e login`/`e2e run --local`. Role có trong `seed.accounts` lấy nguyên từ seed; role còn thiếu dùng email `e2e-<role>@<seed.tenant>.zenify.local` và mật khẩu `seed.password`, tạo qua hub `https://hub-<slug>.<domain>` và be `https://be-<slug>.<domain>` với tài khoản seed `administrator`: login được thì để nguyên; hub báo sai mật khẩu thì tìm user (chưa có thì tạo), reset sang mật khẩu tạm rồi tự đổi về `seed.password`; mọi lỗi khác (ví dụ hub 429) không reset. Chạy lại deploy thì làm lại được và không đổi gì khi user đã đúng.

- Thiếu `seed.password`: bỏ qua bước này, in cảnh báo `accounts: seed.password is not set, no accounts file` ra stderr, không có `accountsFile`.
- Thiếu `seed.tenantId`/`groupId`: không tạo user mới, in cảnh báo `accounts: seed.tenantId/groupId not set, only seed roles written`, file chỉ có các role seed.
- Lỗi ở một role: deploy thất bại (`status: failed`, `error` nêu role và bước, ví dụ `accounts: role sale: create user: …`) và không ghi file accounts. Bước này không in mật khẩu ra log, lỗi hay JSON; mật khẩu chỉ nằm trong file.

Với `--json`, stdout chỉ có một object `{slug, namespace, profile, urls:{<svc>:<url>}, images:{<repo>:{tag,source}}, tree:{<repo>:<fp>}, login:{email,domain}, status, error, accountsFile}`; `accountsFile` là đường dẫn tuyệt đối của file accounts (vắng khi không ghi file); `tree` là fingerprint 10 ký tự của worktree (HEAD + diff + file untracked) cho mỗi repo có `source: worktree`, trùng giá trị ship tính trong worktree đó; `status` là `ready` hoặc `failed` (kèm `error`), các bước in ra stderr.

Laptop chưa tự có `/etc/hosts` cho env mới (sẽ có ở lát sau); trên devbox thì DNS đã phân giải sẵn mọi host dưới `<domain>`.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Bắt buộc: nhắm devbox k3s cục bộ. |
| `--slug` | Slug của env. Mặc định là worktree mà thư mục hiện tại nằm trong. `base` bị từ chối. |
| `--profile` | `core` hoặc `full`: bộ app của env. Mặc định là profile đã lưu của env, chưa có thì `core`. Giá trị khác thoát mã 2. |
| `--refresh-base` | Bỏ các tag env này đang giữ: repo không có worktree lấy lại tag hiện tại của env `base`, image phụ thuộc slug được build lại từ `origin/<baseRef>`. |
| `--chart-ref` | Ref của repo helm cho chart env. Mặc định là `chartRef` trong config, không có thì ref của platform đang chạy, không có nữa thì `main`. |
| `--json` | In một báo cáo JSON ra stdout (các bước ra stderr). |
| `--verbose` | In mọi dòng log build ra màn hình (file log luôn có đủ). |

## Ví dụ

```bash
cd repos/contact-center-web/.worktrees/my-feature
zenify infra deploy --local
zenify infra deploy --local --slug my-feature --profile full --json
```

## Lệnh liên quan

- [zenify infra](./zenify_infra): Dựng và quản lý devbox k3s cục bộ (k3s, ArgoCD, platform, env `base`) trên một máy Linux, theo cấu hình `infra.json` của workspace.

<!-- Generated by zenify docs gen: prose from internal/docsgen/catalog, facts from the command tree. -->
