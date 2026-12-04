---
title: zenify infra up
---

[Lệnh CLI](/reference/cli/) / `zenify infra up`

# `zenify infra up`

Cài hoặc tiếp tục cài devbox k3s cục bộ tới env `base` chạy được, chạy lại an toàn.

## Cú pháp

```text
zenify infra up [flags]
```

## Khi nào dùng

Lần đầu dựng devbox, hoặc chạy lại sau khi một bước lỗi giữa chừng. Bước đã xong được nhận ra và in `unchanged`, không cài lại k3s hay ArgoCD.

## Kết quả

Lệnh chạy preflight trước: mọi vấn đề (OS, systemd, sudo, RAM (tối thiểu máy 12 GB cho `core`, máy 16 GB cho `full`; so với MemTotal mà máy đó báo, tức 11 và 15 GiB, theo profile đang chọn), đĩa, phiên bản k3s, `build-secrets` khi không có `NPM_TOKEN` và `gh auth token` cũng lỗi (secret build phải nằm trên một dòng, vì log che secret theo từng dòng), tool thiếu) được in cùng cách sửa, rồi lệnh thoát khác 0 trước khi đổi bất cứ thứ gì. Lệnh đọc `infra.json` trước cả preflight (thiếu file thì dừng). Qua preflight, lệnh giữ khoá `~/.zenify/infra/infra.lock`, rồi lần lượt: cài hoặc khôi phục k3s (ghi config, registry mirror, firewall trước khi chạy installer để lần khởi động đầu đọc đúng; chỉ restart k3s khi đã boot xong: API trả lời, node Ready, các CRD `addons.k3s.cattle.io`, `helmcharts.helm.cattle.io`, `helmchartconfigs.helm.cattle.io` Established; CRD kẹt `Established=False` thì dừng và in cách khôi phục, kể cả thử lại lần restart lỗi trước đó), xác định domain và chart ref rồi kiểm lệch so với platform đang chạy, cài ArgoCD (cài lại manifest pin khi một workload ArgoCD còn thiếu hoặc lệch phiên bản), lưu token `gh auth token` cho repo helm (không in token), apply `local-platform` và chờ Synced/Healthy, tin CA nội bộ (hệ thống + NSS), cấu hình split DNS cho `<domain>` trên `cni0` và luôn restart unit `zenify-infra-dns`, quét `<ws>/repos/*` lấy mọi repo có `Dockerfile` ở base ref (trừ repo trong `builds[]` và `scan.exclude`; mỗi repo chỉ `git fetch --no-tags origin -- <nhánh base>` (ref không dạng `origin/<nhánh>`, như tag, thì `git fetch origin` để lấy cả tag mới; nhánh bắt đầu bằng `-` bị từ chối), mỗi lệnh git giới hạn 60 giây và không hỏi mật khẩu; fetch lỗi (mạng) không dừng lệnh: in `scan: <repo> fetch failed, probing the local <ref>: <lý do>` rồi dò trên ref đã fetch trước đó, bước build fetch lại và chỉ image đó lỗi nếu mạng vẫn hỏng; repo không app nào dùng mà dò lỗi thì bị bỏ với dòng `scan: skipping <repo>: <lý do>`, còn repo một app (mọi profile) dùng thì lỗi dò vẫn dừng lệnh; URL trong lỗi git bị che user:pass) rồi build `builds[]` theo thứ tự, sau đó các repo quét được theo tên, vào registry nội bộ (bỏ qua tag đã có), tạo hoặc cập nhật ConfigMap `local-ca` (key `ca.crt`, CA nội bộ) trong namespace `env-base`, apply env `base` pha 1 (chỉ các app `phase: 1`, tức datastore và seed, để seed chạy trên DB rỗng), chờ `env-base` rồi từng Application con của pha 1 (tới khi Job seed xong), rồi pha 2 (bật các app `phase: 2`) và chờ `env-base` cùng mọi Application con. Env đã có bất kỳ app pha 2 nào thì bỏ pha 1. Đầu lệnh in danh sách bước có đánh số (`preflight`, `k3s`, `target`, `argocd`, `repo-credential`, `platform`, `ca`, `dns`, `buildctl`, `build <image>` cho từng image của `builds[]`; image quét thêm được chèn sau các bước `build` của `builds[]`, trước `env-ca`; danh sách là `buildctl`, `env-ca`, `env-phase-1`, `env-phase-2`, `state`), mỗi bước `pending`, cùng đường dẫn log `~/.zenify/infra/logs/up-<thời điểm>.log`. Trên terminal, bước đang chạy có spinner kèm việc đang làm (ví dụ `waiting application env-base Synced/Healthy`), thời gian đã chờ và dòng cuối của log build; khi xong in `✓` kèm `changed`/`unchanged` và thời gian, `•` cho bước bỏ qua (tag đã có, pha 1 khi app đã chạy), `✗` kèm lỗi. Khi không phải terminal (pipe, CI, `NO_COLOR`), lệnh không in spinner hay mã ANSI mà in một dòng cho mỗi lần đổi trạng thái hoặc việc đang làm. Log build chỉ hiện dạng một dòng cuối trên spinner, đầy đủ trong file log (secret đã che); `--verbose` in hết ra màn hình. Lỗi nêu tên bước, in đường dẫn log và thoát khác 0. Ctrl-C dừng spinner, in bước đang dừng và nhắc chạy lại `zenify infra up --local` kèm đúng các cờ đã dùng (`--profile`, `--chart-ref`, từng `--ref`, từng `--only`) để tiếp tục; `down` bị ngắt cũng nhắc lại `--purge` nếu đã dùng. Một image build lỗi không dừng lệnh: bước đó hiện `✗` kèm dòng lỗi chính (ưu tiên dòng `npm error` có mã, rồi dòng `error:` của buildctl, rồi dòng `ERROR:`, cuối cùng là dòng cuối; tối đa 200 ký tự, kèm gợi ý kiểm tra bộ nhớ buildkitd khi mất kết nối; secret đã che, log đầy đủ trong file log) và các image sau vẫn build. Hết các bước build, lệnh in bảng `image · OK|FAIL|SKIP · thời gian · lý do` (SKIP = tag đã có), và dòng `built, no deploy config: <image>` (`image ready, no deploy config: <image>` khi tag đã có) cho image quét thêm mà không mục `envApps[]` nào của profile đang chọn dùng (image chỉ app ngoài profile dùng in `image ready, not in profile <profile>: <image>`) (image khai trong `builds[]` không bị báo). App có image lỗi mà đã chạy trong env thì giữ nguyên tag đang chạy (in `kept <key> at <tag>: image <repo> failed`) để không bị xoá; chưa chạy thì bị bỏ khỏi pha 2 (không có Application, in `skipped <key>: image <repo> failed`); phần còn lại vẫn deploy; có image lỗi hoặc app bị bỏ thì lệnh thoát khác 0 sau khi deploy, nêu tên từng thứ bị bỏ, và `state.json` vẫn được ghi để chạy lại `up` chỉ build lại phần lỗi. Riêng image seed lỗi thì lệnh dừng ngay, không build image còn lại, trước pha 1 (thoát khác 0, không ghi state). Hễ deploy xong (kể cả khi có image lỗi; không ghi khi image seed lỗi) lệnh ghi `~/.zenify/infra/state.json` (domain, profile và `configRevision`, commit helm đã sync cho app seed); chỉ khi mọi image OK lệnh mới in URL các app cùng email, tenant domain và mật khẩu `seed.password` của tài khoản seed (không có thì in `seed.passwordHint`).

Domain lấy theo thứ tự: `zenify infra config`, `state.json`, platform đang chạy (`local-platform`), rồi `zenify.test`. Env `base` dùng host không có slug (`<svc>.<domain>`; build arg có biến `baseOnly` nhận `1`), env khác dùng `<svc>-<slug>.<domain>`. Chart ref lấy theo thứ tự: `--chart-ref`, config, platform đang chạy, rồi `main`. Nếu giá trị không đến từ cờ hay config mà khác platform đang chạy, lệnh dừng trước khi đổi gì, in cả hai giá trị và cách đổi có chủ đích. Trước pha 2 (kể cả khi bỏ pha 1), lệnh gắn `argocd.argoproj.io/refresh=hard` cho `env-<slug>` và các Application con đang có, ra một sync operation cho app `seed` (để hook PreSync thêm key mới vào Secret; bỏ qua khi app seed đang Synced/Healthy đúng commit mà lần `up` trước đã lưu trong `configRevision`), chờ nó xong rồi đặt `podAnnotations."zenify.dev/config-revision"` (key values do kit giữ, như `image.tag`) bằng commit đã sync cho mọi app có `repo`, nên pod tự roll khi config helm đổi. Khi chạy lại, lệnh giữ `createdAt` của lần cài đầu. `--ref` với repo không có trong `builds[]` hay repo quét được, `--profile` ngoài `core`/`full`, hoặc profile ghi trong `state.json` không hợp lệ thoát mã 2 và liệt kê repo hợp lệ.

Lệnh chỉ nhận trạng thái Synced/Healthy khi Argo đã so sánh với đúng spec vừa apply (`status.sync.comparedTo.source` trùng `spec.source`), và chờ Application con chưa được tạo tới hết thời gian chờ.

## Chạy từ laptop

`zenify infra up --remote [<tên>]` dựng devbox mà không cần SSH tay vào. Điều kiện: máy này có `zenify` bản release và `gh` đã đăng nhập; devbox là Ubuntu/Debian (systemd, x86_64 hoặc arm64), nhận SSH bằng key (key có passphrase phải nạp vào ssh-agent; không hỗ trợ đăng nhập bằng mật khẩu), user có quyền sudo, và đã có key SSH GitHub để clone repo. Thông tin devbox (tên, host, user, port, key; không có mật khẩu) lưu ở `~/.zenify/devices.json` (hoặc `$ZENIFY_HOME`), quyền 0600. Chưa có tên hoặc chưa lưu thì lệnh hỏi tương tác (cần terminal); có đúng một devbox đã lưu thì không cần gõ tên, có nhiều thì lệnh dừng và liệt kê tên.

Lệnh chạy 11 bước theo thứ tự, mỗi bước in `<bước> ok|skip|changed`; bước đã đạt thì `skip`, nên chạy lại an toàn:

1. `connect`: SSH vào devbox.
2. `os`: `ID` hoặc `ID_LIKE` chứa `debian`/`ubuntu`, có systemd, kiến trúc x86_64 hoặc arm64.
3. `sudo`: kiểm `sudo -n true`. Chưa được thì hỏi `[y/N]` rồi ghi `/etc/sudoers.d/zenify-<user>` (`<user> ALL=(ALL) NOPASSWD:ALL`, mode 0440, kiểm bằng `visudo -cf`); sudo hỏi mật khẩu một lần trên terminal của bạn, kit không lưu. Trả lời `N` hoặc không có terminal thì lệnh dừng và in lệnh để bạn tự ghi.
4. `tools`: cài bằng `apt-get` các tool thiếu trong `curl`, `git`, `certutil` (`libnss3-tools`), `nft` (`nftables`), `resolvectl` (`systemd-resolved`); `gh` cài từ repo `cli.github.com`.
5. `zenify`: devbox có cùng phiên bản `zenify` thì bỏ qua, không thì cài qua `install.sh` đúng tag của máy này. Bản dev build không cài được: devbox đã có `zenify` thì giữ nguyên kèm cảnh báo, chưa có thì dừng.
6. `gh-auth`: devbox chưa đăng nhập `gh` thì đẩy token của máy này qua stdin (`gh auth login --with-token`), token không nằm trong argv hay file.
7. `github-ssh`: devbox phải clone được từ GitHub qua SSH; không thì dừng và in cách tạo key: `ssh-keygen -t ed25519`, rồi thêm `~/.ssh/id_ed25519.pub` vào GitHub bằng `gh auth refresh -h github.com -s admin:public_key && gh ssh-key add ~/.ssh/id_ed25519.pub` (token `gh` mặc định thiếu scope `admin:public_key`) hoặc dán vào https://github.com/settings/keys, sau đó chạy lại `zenify infra up --remote <tên>`.
8. `workspace`: devbox chưa có workspace thì chạy `zenify up --non-interactive --apply --workspace <dir>` (mặc định `~/zenify`). Onboarding thoát khác 0 nhưng workspace và `~/.zenify/knowledge/.config/infra.json` đã có thì chỉ cảnh báo rồi đi tiếp (nguyên nhân thường gặp: devbox không có Claude Code).
9. `build-secrets`: đọc `infra.json` của devbox, lấy giá trị các secret build nó khai (`builds[].secrets`, `builds[].optionalSecrets`, `scan.optionalSecrets`, trừ `npm_token` vì devbox tự lấy từ `gh`) trên máy này (env trước, rồi kit env store của workspace máy này nếu có) và đẩy qua stdin vào một file tạm quyền 0600 trên devbox; bước `up` nạp file đó vào env rồi xoá trước khi chạy, nên giá trị của máy này thắng giá trị lưu trên devbox. Giá trị không nằm trong argv hay output. Secret máy này không có, hoặc có nhưng nhiều dòng, thì in tên key và devbox dùng giá trị của nó; không có secret nào thì in `build-secrets skip`, đọc hay parse `infra.json` của devbox lỗi (vd khác phiên bản kit) thì in `build-secrets skip (<lý do>)` và đi tiếp. Bước `up` không chạy được (ssh lỗi) thì file tạm bị xoá.
10. `up`: chạy `zenify infra up --local` trên devbox, cùng `--profile`, `--chart-ref`, `--ref`, `--only` đã truyền (bảng chọn image hiện ngay trên terminal của máy này vì SSH có cấp terminal), và in kết quả ngay trên terminal; mã thoát của lệnh này là mã thoát của `--remote`.
11. `laptop` (cả khi `up` lỗi): đọc URL các app đã deploy và CA bằng `zenify infra show --local --json` trên devbox, ghi block `# BEGIN zenify devbox <tên>` … `# END zenify devbox <tên>` vào `/etc/hosts` (mỗi host trỏ về IPv4 của devbox; chỉ host thuộc domain của env; chạy lại thay block, block thiếu `END` thì dừng) và tin CA của devbox dưới tên `zenify-devbox-<tên>` (kho hệ thống theo distro: Arch/Omarchy và Fedora qua `update-ca-trust` với thư mục anchors riêng, Debian/Ubuntu qua `update-ca-certificates`; NSS khi có `certutil` gồm `~/.pki/nssdb` và từng profile Firefox, bắt buộc trên Debian/Ubuntu; mọi kiểm tra CA chạy trước khi sửa `/etc/hosts`). Host đã được dòng khác trỏ về IP khác thì dừng, không ghi. `sudo -v` trên máy này chỉ chạy khi có gì cần đổi; không đổi gì thì in `laptop skip`. Chỉ Linux; hệ khác in dòng hosts cần thêm tay. Lỗi ở bước này làm `--remote` thoát khác 0 chỉ khi `up` thành công. Traefik nghe `hostPort` 80/443 trên devbox nên laptop trong LAN gọi được env.

Bước nào lỗi thì lệnh dừng, nêu tên bước và in dòng `rerun: zenify infra up --remote <tên> ...` để chạy lại sau khi sửa.

## Cờ

| Cờ | Ý nghĩa |
|---|---|
| `--local` | Chạy trên chính máy này (devbox k3s cục bộ). Cần `--local` hoặc `--remote`, hai cờ loại trừ nhau. |
| `--remote` | Chạy từ máy này: chuẩn bị một devbox qua SSH rồi chạy `up --local` trên đó. Nhận một tên devbox tuỳ chọn (`--remote devbox`). |
| `--remote-workspace` | Chỉ cùng `--remote`: thư mục workspace trên devbox khi devbox chưa có workspace (mặc định `~/zenify`). Devbox đã có workspace thì cờ bị bỏ qua kèm cảnh báo. |
| `--verbose` | In mọi dòng log build ra màn hình (file log luôn có đủ). |
| `--chart-ref` | Ref của repo helm cho chart platform và env. Mặc định là `chartRef` trong config, không có thì ref của platform đang chạy, không có nữa thì `main`. |
| `--profile` | `core` hoặc `full`: bộ app của env (`envApps[].profiles` trong `infra.json`; app không khai `profiles` thuộc cả hai). Mặc định là profile đã lưu trong `state.json` bởi lần `up` trước, chưa có thì `core`. Đổi profile tắt (`enabled: false`) app ngoài profile mới chọn. Giá trị khác thoát mã 2. Profile được ghi vào `state.json` và `status`, `show` đọc lại từ đó. Các dòng `skipped`, `kept` và `no deploy config` chỉ xét app của profile đang chọn. |
| `--ref` | `<repo>=<ref>` để build repo đó từ ref khác `baseRef` của nó; lặp lại được; repo phải có trong `builds[]` hoặc là repo quét được (kiểm sau bước quét, sai thì thoát mã 2 và liệt kê repo hợp lệ). Không có `--ref` thì dùng `baseRef` trong `.claude/worktree.json` của repo; repo không có file đó (máy mới) thì build từ nhánh mặc định của origin (`origin/HEAD`, tự chạy `git remote set-head origin --auto` một lần nếu chưa đặt). File có nhưng lỗi thì lệnh dừng. |
| `--only` | `<repo>`: chỉ build repo này; lặp lại được. Base image (mục `builds[]` có `tag` cố định) và image seed luôn được build. App dùng repo không được chọn mà đã chạy thì giữ tag đang chạy (`kept <key> at <tag>: image <repo> not selected`), chưa chạy thì không bật (`skipped <key>: image <repo> not selected`); bảng build ghi `OFF · not selected` và lệnh không vì thế mà thoát khác 0. Không có cờ: trên terminal lệnh hỏi `Basic` (repo mà app của profile đang chọn dùng), `Full` (mọi image) hoặc `Custom` (tick từng repo, `Basic` tick sẵn), lựa chọn được ghi vào lệnh chạy lại dưới dạng `--only`; không phải terminal thì build mọi image. Repo không có trong `builds[]` hay repo quét được thì thoát mã 2 và liệt kê repo hợp lệ. |

## Ví dụ

```bash
zenify infra up --local
zenify infra up --local --chart-ref feat/local-env --ref my-web=origin/feat/x
zenify infra up --remote devbox
```

## Lệnh liên quan

- [zenify infra](./zenify_infra): Dựng và quản lý devbox k3s cục bộ (k3s, ArgoCD, platform, env `base`) trên một máy Linux, theo cấu hình `infra.json` của workspace.

<!-- Generated by zenify docs gen: prose from internal/docsgen/catalog, facts from the command tree. -->
