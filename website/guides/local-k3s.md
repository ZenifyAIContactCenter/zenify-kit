---
title: Devbox k3s cục bộ
---

# Devbox k3s cục bộ với `zenify infra`

[`zenify infra`](/reference/cli/zenify_infra) dựng trên một máy Linux (Ubuntu Server, systemd, sudo không cần mật khẩu) một cluster k3s riêng, ArgoCD, chart `local-platform` (kèm OpenBao giữ biến `.env` của env) và env `base` gồm các datastore, app và dữ liệu seed mà workspace khai báo. `up` nhận `--local` (chạy trên chính devbox) hoặc `--remote` (chạy từ laptop, xem [Cài từ laptop](#cai-tu-laptop)); các lệnh còn lại cần `--local`.

## Trước khi chạy

- Knowledge store có `<store>/.config/infra.json`: repo helm, danh sách image cần build, các app của env và tài khoản seed. Binary của kit không chứa các giá trị này; schema xem ở [`zenify infra`](/reference/cli/zenify_infra). Thiếu file thì `up`, `status`, `show` dừng và nêu đường dẫn file.
- `gh auth login` xong: token của `gh` dùng để ArgoCD đọc repo helm và làm `NPM_TOKEN` khi build.
- Có `curl`, `git`, `gh`, `certutil` (gói `libnss3-tools`), `nft` (gói `nftables`), `resolvectl` (systemd-resolved), tối thiểu máy 12 GB RAM cho profile `core` hoặc máy 16 GB cho `full` (build web cạnh env `full` làm buildkitd bị OOM trên máy nhỏ hơn) và 30 GiB trống cho `/var/lib/rancher` khi cài lần đầu (chạy lại `up` trên devbox đã cài chỉ cần 10 GiB).

Thiếu điều kiện nào, [`zenify infra up --local`](/reference/cli/zenify_infra_up) in hết các vấn đề kèm cách sửa và dừng trước khi đổi gì trên máy.

Kubeconfig admin của k3s (`/etc/rancher/k3s/k3s.yaml`) có quyền `0640`, chỉ root và group chính của bạn đọc được; mọi lệnh `kubectl` của kit dùng file này, không dùng context mặc định của bạn.

## Dựng và kiểm tra

```bash
zenify infra config --local --domain devbox2.test   # tuỳ chọn; mặc định zenify.test
zenify infra up --local
zenify infra status --local
zenify infra show --local
```

[`zenify infra show --local`](/reference/cli/zenify_infra_show) in URL, repo, image tag đang chạy của từng app, tài khoản seed kèm tenant và mật khẩu (`seed.password` trong `infra.json`) và cách vào cluster (kubeconfig, registry, ArgoCD). Dùng `kubectl`, xem log, ArgoCD và registry trên devbox: xem [Làm việc trên devbox k3s](/guides/local-k3s-dev).

`up` in trước danh sách bước có đánh số, rồi hiện bước đang chạy và việc nó đang chờ; log đầy đủ nằm ở `~/.zenify/infra/logs/` (đường dẫn in ở đầu lệnh), `--verbose` in cả log build ra màn hình. `up` quét `<ws>/repos/*` lấy mọi repo có `Dockerfile` ở base ref và build thêm image cho chúng (sau các image trong `builds[]`). Một image build lỗi không dừng `up`: bước đó hiện `✗` kèm dòng lỗi cuối, các image sau vẫn build, rồi `up` in bảng `image · OK|FAIL|SKIP · thời gian · lý do`. App dùng image lỗi mà đã chạy thì giữ tag đang chạy (in `kept <app> at <tag>: image <repo> failed`), chưa chạy thì bị bỏ khỏi env (in `skipped <app>: image <repo> failed`), phần còn lại vẫn deploy và `state.json` vẫn ghi, nhưng `up` thoát khác 0 và nêu tên image lỗi cùng app bị bỏ; sửa nguyên nhân rồi chạy lại `up`, chỉ phần lỗi được build lại. Image seed lỗi thì `up` dừng trước khi deploy. `up` chạy lại được: bước đã xong in `unchanged`; bị Ctrl-C giữa chừng thì chạy lại `up` để tiếp tục. Khi đã có platform, `up` giữ domain và chart ref đang chạy; muốn đổi thì đặt rõ domain bằng `zenify infra config --local --domain <x>.test` hoặc chart ref bằng `zenify infra up --local --chart-ref <ref>`, nếu không lệnh dừng và báo khác biệt. `up --local --profile core|full` chọn bộ app của env: `infra.json` đánh dấu từng app bằng `profiles` (thiếu = cả hai, nên datastore và seed luôn có); app ngoài profile bị tắt (`enabled: false`), nên đổi từ `full` sang `core` gỡ các app chỉ thuộc `full`. Không có cờ thì `up` dùng profile đã lưu trong `state.json`, chưa có thì `core`; `status` và `show` chỉ liệt kê app của profile đó. Mỗi lần `up` làm mới config helm của env (hard refresh các Application, sync app seed để hook chạy, gắn commit đã sync vào pod annotation `zenify.dev/config-revision` nên pod roll khi config đổi). Khi xong, lệnh in URL các app (env `base` không có slug trong host, ví dụ `web.zenify.test`; env khác là `<svc>-<slug>.<domain>`), email, tenant domain và mật khẩu của tài khoản seed (`seed.password`; không có thì in `seed.passwordHint`). Trước pha 1, lệnh đặt CA nội bộ vào ConfigMap `local-ca` (key `ca.crt`) của namespace env để pod tin HTTPS của env. Nếu URL không mở được, [`zenify infra status --local`](/reference/cli/zenify_infra_status) cho biết DNS có resolve không và CA đã được tin chưa.

**Chọn image cần build.** Quét xong, nếu chạy trong terminal, `up` hỏi build những image nào: `Basic` (repo mà các app của profile đang chạy dùng, ví dụ với `core` là backend, hub và web), `Full` (mọi image, như trước) hoặc `Custom` (danh sách repo để tick, `Basic` được tick sẵn). Base image (mục `builds[]` có `tag` cố định, ví dụ `zenify/base-spa`, `zenify/base-node`) và image seed luôn được build, không nằm trong danh sách chọn; base đã có trong registry thì bỏ qua trong khoảng 1 giây. Repo không được chọn hiện `not selected` trong danh sách bước và `OFF` trong bảng; app dùng nó mà đã chạy thì giữ tag đang chạy (`kept <app> at <tag>: image <repo> not selected`), chưa chạy thì không bật (`skipped <app>: image <repo> not selected`), và việc này không làm `up` thoát khác 0. Không hỏi lại khi chạy lại: truyền `--only <repo>` (lặp được) thì `up` build đúng các repo đó, lệnh chạy lại mà `up` in ra đã kèm `--only` theo lựa chọn vừa rồi. Không có terminal (CI, script) và không có `--only` thì `up` build mọi image. Nhiều base có thể build từ cùng một repo (mỗi base một mục `builds[]`, khác `image`); repo mà app của env hoặc seed deploy thì chỉ được khai báo một lần.

## Cài từ laptop {#cai-tu-laptop}

Không cần SSH tay vào devbox: [`zenify infra up --remote`](/reference/cli/zenify_infra_up) chuẩn bị devbox qua SSH rồi chạy `up --local` trên đó.

Điều kiện:

- Laptop có `zenify` bản release và `gh auth login` xong (token được chuyển sang devbox qua stdin).
- Devbox là Ubuntu/Debian có systemd, nhận SSH bằng key (key có passphrase phải nạp vào ssh-agent), user có quyền sudo (mật khẩu sudo chỉ nhập một lần, không được lưu), và đã có key SSH GitHub (`ssh -T git@github.com` thành công): kit không tự tạo key này. Chưa có thì trên devbox chạy `ssh-keygen -t ed25519`, rồi thêm `~/.ssh/id_ed25519.pub` vào GitHub bằng `gh auth refresh -h github.com -s admin:public_key && gh ssh-key add ~/.ssh/id_ed25519.pub` (token `gh` mặc định thiếu scope `admin:public_key`) hoặc dán vào https://github.com/settings/keys, sau đó chạy lại `zenify infra up --remote <tên>`.

```bash
zenify infra up --remote devbox                      # lần đầu hỏi host, user, port, key rồi lưu vào ~/.zenify/devices.json
zenify infra up --remote devbox --remote-workspace '~/zenify'   # giữ dấu nháy: ~ mở rộng trên devbox, không phải trên laptop
```

Lệnh tự làm 11 bước, in `ok`/`skip`/`changed` cho từng bước: `connect`, `os`, `sudo` (hỏi `[y/N]` rồi ghi `/etc/sudoers.d/zenify-<user>`), `tools` (`curl`, `git`, `libnss3-tools`, `nftables`, `systemd-resolved`, `gh`), `zenify` (cài đúng phiên bản của laptop), `gh-auth`, `github-ssh`, `workspace` (`zenify up` với workspace mặc định `~/zenify`; workspace chỉ được coi là xong khi có con trỏ workspace (theo `ZENIFY_HOME`), `infra.json` và kế hoạch `zenify up --json` không còn repo `CLONE`, nên lần clone lỗi trước sẽ được chạy lại; nếu lệnh thoát khác 0 nhưng workspace đã xong thì chỉ cảnh báo, thường do devbox không có Claude Code), `build-secrets` (secret build mà `infra.json` khai, như `NPM_TASKFORCESH_TOKEN`, lấy từ env hoặc kit env store của laptop rồi đưa sang lần `up` trên devbox qua file tạm 0600, thắng giá trị lưu trên devbox; laptop không có thì devbox dùng giá trị của nó; `npm_token` để devbox tự lấy từ `gh`), `up` (`infra up --local` trên devbox), `laptop` (mở env từ laptop, xem dưới). Bước lỗi thì lệnh dừng và in dòng `rerun:` để chạy lại; bước đã xong tự `skip`.

Gỡ những gì `--remote` đã làm, chạy trên devbox: `sudo rm /etc/sudoers.d/zenify-<user>` (thay `.` trong tên user bằng `_`), `gh auth logout`, `zenify infra down --local --apply --purge`. Muốn quên devbox trên laptop thì xoá mục của nó trong `~/.zenify/devices.json`.

**Mở env từ laptop.** Traefik trên devbox nghe ở cổng 80/443 của mọi địa chỉ (`0.0.0.0`, qua `hostPort`), nên máy trong LAN gọi được env qua IP devbox. Sau bước `up` (cả khi `up` có image lỗi), bước `laptop` đọc URL các app đã deploy và CA bằng `zenify infra show --local --json` trên devbox, rồi:

- ghi vào `/etc/hosts` của laptop một block `# BEGIN zenify devbox <tên>` … `# END zenify devbox <tên>` trỏ từng host (`be.zenify.test`, `web.zenify.test`, ...) về IP devbox đã lưu (tên host thì lấy địa chỉ IPv4; alias trong `~/.ssh/config` không phân giải được, hãy lưu devbox bằng IP); chạy lại thì thay block đó, các dòng khác giữ nguyên; block thiếu dòng `END` thì lệnh dừng, không sửa file; host ngoài domain của env, hoặc domain không kết thúc bằng `.test`, bị từ chối; host mà một dòng khác (ví dụ block của devbox khác cùng domain `zenify.test`) đã trỏ về IP khác thì bước dừng và nhắc xoá dòng đó hoặc đặt domain riêng bằng `zenify infra config --domain`; devbox lưu bằng IPv6 thì báo lỗi, hãy lưu bằng IPv4;
- tin CA của devbox dưới tên riêng của devbox đó (`zenify-devbox-<tên>.crt`, nên nhiều devbox không đè CA của nhau), vào kho hệ thống theo distro: Arch/Omarchy `/etc/ca-certificates/trust-source/anchors/` + `update-ca-trust`, Fedora `/etc/pki/ca-trust/source/anchors/` + `update-ca-trust`, Debian/Ubuntu `/usr/local/share/ca-certificates/` + `update-ca-certificates`. Có `certutil` thì thêm cả vào NSS với nickname `zenify-devbox-<tên>`: kho chung `~/.pki/nssdb` (Chrome) và kho của từng profile Firefox (`~/.mozilla/firefox/*`, cả bản snap). Trên Arch và Fedora, NSS đọc kho hệ thống nên không cần `certutil`; trên Debian/Ubuntu Chrome và Firefox chỉ đọc NSS, nên thiếu `certutil` thì bước dừng trước khi đổi gì (kể cả `/etc/hosts`) và nhắc cài `libnss3-tools`. CA đã có trong file nhưng chưa vào bundle hệ thống (lần cập nhật trước lỗi) thì được cập nhật lại.

Mật khẩu sudo của laptop chỉ được hỏi một lần, và chỉ khi có gì cần đổi; chạy lại khi hosts và CA đã đúng thì in `laptop skip` và không hỏi. Chỉ laptop Linux được cấu hình; macOS và hệ khác chỉ in các dòng hosts cần thêm và đường dẫn CA trên devbox. Bước `laptop` lỗi khi `up` thành công thì `--remote` thoát khác 0; khi `up` đã lỗi thì chỉ in cảnh báo. Gỡ trên laptop: xoá block `zenify devbox <tên>` trong `/etc/hosts`, `sudo rm /etc/ca-certificates/trust-source/anchors/zenify-devbox-<tên>.crt && sudo update-ca-trust` (Arch).

## Env theo worktree

Mỗi worktree có thể có env riêng `env-<slug>` (host `<svc>-<slug>.<domain>`), tách khỏi `base`. Trên devbox, đứng trong worktree (`repos/<repo>/.worktrees/<slug>`):

```bash
zenify infra deploy --local            # build image từ worktree, dựng env-<slug>
zenify infra ls --local                # slug, profile, sync/health, URL web, cột orphan
zenify infra logs web --local -f       # log của một svc (ngoài worktree: thêm --slug)
zenify infra rm <slug> --local         # preview
zenify infra rm <slug> --local --apply # xoá env (Application, namespace, volume)
zenify infra rm --orphans --local --apply
```

- [`deploy`](/reference/cli/zenify_infra_deploy) build repo có worktree cùng slug từ worktree (gồm thay đổi chưa commit); image gốc có tag cố định build từ base ref một lần; image phụ thuộc slug (như web) dùng lại tag env đã deploy, lần đầu thì build từ `origin/<baseRef>`; phần còn lại dùng tag của env, chưa có thì tag của `base`, chưa có nữa thì build. `--refresh-base` bỏ các tag env đang giữ: repo không có worktree lấy lại tag hiện tại của `base`, image phụ thuộc slug được build lại. Image lỗi thì không apply gì. Profile `core`/`full` được nhớ ở env, lần sau không cần truyền lại.
- [`ls`](/reference/cli/zenify_infra_ls) đánh dấu `orphan` cho env không còn worktree nào; [`rm --orphans`](/reference/cli/zenify_infra_rm) xoá đúng các env đó. `rm` mặc định chỉ preview, cần `--apply`.
- `/znf:sweep` trên devbox tự xoá env của worktree sau khi xoá worktree.
- Số env bị chặn bởi `maxEnvs` (đặt bằng `zenify infra config --local --max-envs <n>`); đủ số thì `deploy` env mới dừng trước khi build.
- Image trong registry nội bộ chưa được dọn khi xoá env.
- Laptop chưa tự có `/etc/hosts` cho env mới; việc này sẽ có ở lát 3. Tạm thời thêm tay các host `<svc>-<slug>.<domain>` trỏ về IP devbox.

Biến `.env` riêng của từng env đặt bằng `zenify infra env set|unset|ls`; chỉ repo có app khai `"openbaoEnv": true` trong `infra.json` mới đọc, và sau khi nâng kit cần chạy `zenify infra up --local` một lần. Chi tiết ở [Làm việc trên devbox k3s](/guides/local-k3s-dev#openbao).

## Agent dùng env local {#agent-dung-env-local}

Mặc định `znf:run` dựng dev server trên host. Với feature `infra` bật, trên devbox agent deploy worktree lên env k3s của nó và kiểm tra trên đó.

- **Bật/tắt:** `zenify feature infra on|off` hoặc dòng **Devbox env** (`znf.infra`) trong `/config`. Mặc định tắt. `zenify infra up --local` tự bật feature khi xong; `zenify infra down --local --apply` tự tắt sau khi env và platform đã bị xoá. Bật feature không cài gì: chưa có `up` thì `infra target` trả `host`.
- **`zenify infra target [--json]`** cho `znf:run` biết nơi verify, theo thứ tự: `ZNF_AUTONOMOUS=1` thì `{"use":"host","reason":"autonomous"}`; feature tắt hoặc ngoài workspace thì `{"use":"host","reason":"feature off"}`; không có state infra trên máy này (laptop) thì `{"use":"host","reason":"no local infra on this machine"}`; còn lại, platform khoẻ thì `{"use":"infra","domain":"zenify.test"}` (kèm `slug` khi đứng trong worktree). Platform không khoẻ (k3s hoặc ArgoCD `not installed`, `local-platform` không `Synced/Healthy`, DNS không resolve) thì thoát 1 với stderr `local infra unhealthy: <thành phần>=<giá trị>, …; run /znf:doctor --infra`. Xem [`zenify infra target`](/reference/cli/zenify_infra_target).
- **`znf:run` với `use: infra`:** không dùng `wt.port`, không dựng dev server; skill chạy `zenify infra deploy --local --json` trong worktree, so `tree` (repo → fingerprint 10 ký tự) với fingerprint tính trong worktree của repo đó (lệch thì deploy lại một lần), rồi trả `urls.web` và `login`. Repo đang sửa không có trong `tree` (không thuộc profile của env) thì skill deploy lại một lần với `--profile full`. Để đăng nhập trên `urls.web`, skill đặt `ZNF_E2E_ACCOUNTS_FILE=<accountsFile>` (file accounts do `deploy` ghi từ `seed.accounts`, xem [Làm việc trên devbox k3s](/guides/local-k3s-dev)) khi gọi `zenify e2e login --url <urls.web> --role <r>`, `zenify e2e run --local --base-url <urls.web>` và `zenify visual check --base-url <urls.web>`; không có `accountsFile` thì báo lại cảnh báo của deploy, không tự bịa tài khoản. 4 role `supervisor`, `team_leader`, `sale`, `sale_team_leader` lấy từ `seed.accounts` trong infra.json, nên dataset seed phải có sẵn các user đó (cùng mật khẩu seed). Exit khác 0 thì skill dừng và chỉ sang `/znf:doctor --infra`, không chạy dev server thay. Xem [`/znf:run`](/reference/skills/run).
- **Dòng SessionStart:** khi feature bật và máy có state infra, đầu phiên in `features: infra on — devbox <domain>, <n> env (<slug>, …); znf:run deploys to https://web-<slug>.<domain>` (`<n>` đếm env khác `base`; không lấy được danh sách thì `? env`).
- **Tip:** khi feature tắt mà máy có state infra, và không còn tip nào khác, dòng tip dưới prompt hiện `Tip: devbox env is off for agents — type "zenify feature infra on"` (xem [Tip dưới prompt](/guides/track-pane#tip-dưới-prompt)).

## Gỡ

[`zenify infra down --local`](/reference/cli/zenify_infra_down) chỉ in preview. Thêm `--apply` để xoá env và platform; thêm `--purge` để gỡ luôn k3s, CA, split DNS, firewall và cache buildkit (`/var/lib/zenify/buildkit`).
