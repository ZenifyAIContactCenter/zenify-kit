---
title: Làm việc trên devbox k3s
---

# Làm việc trên devbox k3s

Trang này dành cho người đã dựng devbox bằng [Devbox k3s cục bộ](/guides/local-k3s) và cần tự xem, sửa, gỡ lỗi env bằng `kubectl`, ArgoCD và registry nội bộ.

## Các lệnh của `zenify infra`

- [`zenify infra up --local`](/reference/cli/zenify_infra_up): cài hoặc sửa k3s, ArgoCD, platform, CA, DNS, build image rồi dựng env `base`. Lệnh hiện từng bước đánh số với việc đang làm và thời gian chờ; log đầy đủ ở `~/.zenify/infra/logs/`. Chạy lại được; bước đã xong in `unchanged`.
- [`zenify infra status --local`](/reference/cli/zenify_infra_status): sức khoẻ k3s, ArgoCD, platform, từng env, DNS và trust CA.
- [`zenify infra show --local`](/reference/cli/zenify_infra_show): URL, repo, image tag của từng app, tài khoản seed, và mục `cluster` (kubeconfig, context, node, registry, ArgoCD, OpenBao nếu có).
- [`zenify infra down --local`](/reference/cli/zenify_infra_down): mặc định chỉ preview; `--apply` xoá env và platform, `--purge` gỡ luôn k3s, CA, DNS, firewall và cache buildkit (`/var/lib/zenify/buildkit`).
- [`deploy`](/reference/cli/zenify_infra_deploy), [`ls`](/reference/cli/zenify_infra_ls), [`logs`](/reference/cli/zenify_infra_logs), [`rm`](/reference/cli/zenify_infra_rm): env theo worktree, xem [Env theo worktree](/guides/local-k3s#env-theo-worktree).

## Env theo worktree: nguồn image và profile

[`zenify infra deploy --local`](/reference/cli/zenify_infra_deploy) chọn nguồn cho từng image của `env-<slug>` theo thứ tự: (1) image gốc có `tag` cố định: build từ base ref, bỏ qua khi tag đã có (kể cả khi repo có worktree); (2) repo có `.worktrees/<slug>`: build từ worktree, gồm cả thay đổi chưa commit và file untracked (`source: worktree`); (3) image phụ thuộc slug (build arg khác của `base`, như web với `PREVIEW_SLUG`): dùng lại tag env này đã deploy, lần đầu hoặc khi có `--refresh-base` thì build từ `origin/<baseRef>` mới nhất; (4) còn lại: tag của chính env, chưa có thì tag env `base` đang chạy, chưa có nữa thì build từ `origin/<baseRef>` (`source: base`). `--refresh-base` bỏ các tag env đang giữ: repo không có worktree lấy lại tag hiện tại của `base`, image phụ thuộc slug được build lại. Mọi image build xong mới apply.

Env chạy xong thì `deploy` ghi `~/.zenify/infra/envs/<slug>/accounts.json` (dòng `accounts: <path>`, trường `accountsFile` trong `--json`). Trỏ `ZNF_E2E_ACCOUNTS_FILE` vào file này để `zenify e2e login`/`e2e run --local` đăng nhập env mà không qua broker. File lấy các role từ `seed.accounts` với mật khẩu `seed.password` (thiếu `seed.password` thì không có file); role E2E nào không có trong `seed.accounts` thì deploy in cảnh báo nêu tên role. `rm --apply` xoá file này cùng env.

Profile của env nằm ở annotation `zenify.dev/profile` trên Application gốc `env-<slug>`:

```bash
kubectl -n argocd get application env-<slug> -o jsonpath='{.metadata.annotations.zenify\.dev/profile}'
```

`zenify infra show --local --json` có trường `profile` cho từng phần tử của `envs`; `zenify infra ls --local --json` in mảng `[{slug, profile, sync, health, url, orphan}]` với `orphan: true` cho env không còn `.worktrees/<slug>`. `deploy` và `rm` không ghi `state.json` (chỉ `up`/`down` ghi).

## kubectl với kubeconfig của devbox

k3s ghi kubeconfig admin ở `/etc/rancher/k3s/k3s.yaml`, quyền `0640`, đọc được bởi group chính của user devbox. Không cần `sudo`:

```bash
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
kubectl get nodes
```

Nếu máy còn kubeconfig của cluster khác (ví dụ cluster chung của team), luôn đặt `KUBECONFIG` như trên hoặc thêm `--kubeconfig /etc/rancher/k3s/k3s.yaml` vào từng lệnh, để không chạy nhầm lên cluster đó. Kit luôn dùng `--kubeconfig` này, không bao giờ dùng context mặc định.

## Pod, log và event của một env

Mỗi env nằm trong namespace `env-<slug>` (env mặc định là `env-base`):

```bash
kubectl -n env-base get pods
kubectl -n env-base logs deploy/<tên-deployment> --tail=200 -f
kubectl -n env-base describe pod <tên-pod>
kubectl -n env-base get events --sort-by=.lastTimestamp
kubectl -n env-base get jobs          # Job seed chạy ở pha 1
```

Platform (registry, buildkitd, `local-dns`, cert-manager) nằm trong namespace `zenify-system`.

## ArgoCD

ArgoCD quản lý mọi thứ qua Application: `local-platform`, root `env-<slug>` và các Application con `<key>-<slug>-local`.

```bash
kubectl -n argocd get applications
kubectl -n argocd get application env-base -o jsonpath='{.status.sync.status}/{.status.health.status}'
kubectl -n argocd annotate application env-base argocd.argoproj.io/refresh=hard --overwrite   # buộc so lại với repo helm
```

Mật khẩu admin ban đầu (user `admin`) có sẵn ở dòng `login:` của `zenify infra show --local`. Đã xoá secret ban đầu sau khi đổi mật khẩu thì `show` in lệnh dưới thay vào:

```bash
kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d
```

Địa chỉ trong cluster là `https://argocd-server.argocd.svc`. Muốn mở UI từ trình duyệt trên devbox khi chưa có Ingress:

```bash
kubectl -n argocd port-forward svc/argocd-server 8080:443
# rồi mở https://localhost:8080
```

`zenify infra show` chỉ in `https://argocd.<domain>` khi Ingress đó tồn tại.

## Registry nội bộ

Registry chạy trong cluster tại ClusterIP `10.43.200.10:5000`. Pod kéo image qua alias `registry.zenify.internal:5000` (k3s chuyển alias này về ClusterIP), host truy cập thẳng ClusterIP qua HTTP:

```bash
curl http://10.43.200.10:5000/v2/_catalog
curl http://10.43.200.10:5000/v2/<name>/tags/list
```

Đẩy một image tự build (Docker cần khai `10.43.200.10:5000` trong `insecure-registries` vì registry dùng HTTP):

```bash
docker tag <image> 10.43.200.10:5000/<name>:<tag>
docker push 10.43.200.10:5000/<name>:<tag>
```

Trong manifest dùng `image: registry.zenify.internal:5000/<name>:<tag>`. `zenify infra up` tự build các image của `builds[]` qua buildkitd trong cluster, không cần Docker.

## DNS và CA từ devbox

- `up` cấu hình split DNS: mọi tên dưới `<domain>` (mặc định `zenify.test`) hỏi DNS của cluster trên interface `cni0`, qua unit `zenify-infra-dns.service`. Kiểm tra bằng `resolvectl query web.zenify.test`; kết quả đúng là IP Traefik `10.43.200.80`.
- CA nội bộ được tin trong kho hệ thống và NSS (Chrome, Firefox). Bản sao ở `~/.zenify/infra/ca.crt`, dùng cho Node: `export NODE_EXTRA_CA_CERTS=~/.zenify/infra/ca.crt`.
- Traefik nghe cổng 80/443 trên mọi địa chỉ của devbox (`hostPort`), nên máy khác trong LAN mở được env khi trỏ host về IP devbox và tin CA; `infra up --remote` tự làm việc đó cho laptop Linux (xem [Cài từ laptop](/guides/local-k3s#cai-tu-laptop)).
- Pod trong env đọc CA từ ConfigMap `local-ca` (key `ca.crt`) của namespace env.

## File cấu hình và trạng thái

- `infra.json` (repo helm, image cần build, app của env, tài khoản seed) nằm ở `<knowledge store>/.config/infra.json`, thường là `~/.zenify/knowledge/.config/infra.json`. Schema xem [`zenify infra`](/reference/cli/zenify_infra).
- `~/.zenify/infra/config.json`: domain, số env tối đa, chart ref. [`zenify infra config`](/reference/cli/zenify_infra_config) chỉ đổi domain và số env tối đa; chart ref chọn bằng `zenify infra up --local --chart-ref <ref>`.
- `~/.zenify/infra/logs/`: hai lần chạy bắt đầu cùng một giây thì lần sau thêm hậu tố `-2`, `-3`, ... vào tên log, không ghi đè log của lần trước.
- `~/.zenify/infra/logs/up-<thời điểm>.log`, `down-<thời điểm>.log`: log đầy đủ của từng lần chạy, gồm log build (secret đã che).
- `~/.zenify/infra/state.json`: domain, phiên bản k3s, ArgoCD của lần `up` thành công gần nhất.

## Lỗi thường gặp

**k3s restart liên tục, một CRD kẹt `Established=False`.** Nếu k3s bị restart giữa lúc đang tạo CRD, CRD đó (thường là `addons.k3s.cattle.io`) kẹt ở `Installing` và k3s lỗi khoảng mỗi 60 giây. `up` không còn restart k3s khi nó chưa boot xong; khi gặp CRD kẹt, lệnh dừng và nêu tên CRD. Khôi phục bằng tay (kit không tự xoá CRD):

```bash
kubectl --kubeconfig /etc/rancher/k3s/k3s.yaml delete crd addons.k3s.cattle.io
sudo systemctl restart k3s
zenify infra up --local
```

**Build image hub lỗi 401 khi `npm install`.** Image hub cần token npm riêng (secret `npm_taskforcesh_token` trong `optionalSecrets`). Thiếu token thì secret không được truyền và registry npm trả 401. Đặt `NPM_TASKFORCESH_TOKEN` trong môi trường hoặc lưu bằng [`zenify env set`](/reference/cli/zenify_env_set), rồi chạy lại `up`.

**`up` dừng vì lệch domain hoặc chart ref.** Platform đang chạy với giá trị khác. Đặt rõ bằng `zenify infra config --local --domain <x>.test` hoặc `zenify infra up --local --chart-ref <ref>`.

**URL không mở được.** Chạy `zenify infra status --local`: dòng DNS cho biết tên có resolve về Traefik không, dòng CA cho biết CA đã được tin chưa.

**Application `Degraded` hoặc `Progressing` mãi.** Xem `kubectl -n env-<slug> get events --sort-by=.lastTimestamp` và log pod lỗi; image chưa có trong registry thì kiểm tra bằng `curl http://10.43.200.10:5000/v2/<name>/tags/list`.

## OpenBao: biến `.env` của app {#openbao}

OpenBao chạy trong namespace `zenify-system` (pod `openbao-0`, Service `openbao`, chỉ ClusterIP) và giữ biến `.env` của từng env. `zenify infra show` in dòng `openbao` với địa chỉ trong cluster. `up` init và unseal OpenBao tự động; khoá unseal nằm ở Secret `openbao-unseal`, root token và recovery key ở Secret `openbao-root`, không lệnh nào in chúng ra.

Mỗi env có đường KV `env/<slug>/<repo>`, một policy và một role `env-<slug>` chỉ đọc được đường của env đó. Lần `deploy` đầu tạo sẵn khoá giữ chỗ `ZNF_ENV=<slug>` để pod khởi động được khi chưa đặt biến nào.

```bash
zenify infra env set FEATURE_X=true --app contact-center-be --local     # ghi rồi restart Deployment của repo
zenify infra env unset FEATURE_X --app contact-center-be --local
zenify infra env ls --app contact-center-be --local [--reveal] [--json]  # mặc định ẩn giá trị, không hiện ZNF_ENV
```

`--slug` mặc định là worktree đang đứng; ngoài worktree thì truyền `--slug`. Biến được ghi vào `/app/.env` của pod lúc khởi động, nên `set` và `unset` restart các Deployment của repo. Giá trị gõ trong `env set KEY=VALUE` hiện trong shell history và danh sách process của devbox. Với secret, dùng `env set KEY` (hỏi ẩn, nhập hai lần) hoặc `env set KEY=-` (đọc từ stdin). `--local` chỉ cần khi context đang là `staging` (xem [Env staging](/guides/staging-env)).

- **Phạm vi 2d-1:** mới nối `contact-center-be`; các repo khác chưa đọc OpenBao. Kit không ghi cứng tên repo: app nào đọc OpenBao do `infra.json` khai bằng `"openbaoEnv": true` trên từng mục `envApps[]`.
- **Bật trong `infra.json` sau khi phát hành kit:** chỉ thêm `"openbaoEnv": true` vào các app `contact-center-be` (api và các worker) của `infra.json` dùng chung SAU khi bản kit có trường này đã phát hành, vì kit cũ từ chối trường lạ (`ParseWorkspace` dùng `DisallowUnknownFields`). Chưa bật thì pod không có injector và `zenify infra env` thoát mã 2. Mọi app cùng một repo phải cùng bật hoặc cùng tắt.
- **Sau khi bật `openbaoEnv`:** chạy `zenify infra up --local` cho env `base` và `zenify infra deploy --local` trong từng worktree, để pod có injector và KV được tạo; trước đó `zenify infra env` dừng và nhắc deploy. App đó phải thuộc profile của env (`core` hoặc `full`).
- **Khoá bị từ chối:** khoá đặt làm container env trong `envs/local/<repo>.yaml` (ví dụ `NODE_ENV`) thì `env set` từ chối và thoát khác 0, vì container env thắng `.env` và giá trị trong OpenBao sẽ không có tác dụng.
- **Giá trị bị từ chối:** `env set` thoát mã 2 với giá trị có xuống dòng, có khoảng trắng ở đầu hay cuối, hoặc chứa cả `'` lẫn `#`, vì dotenv không đọc lại đúng. Các ký tự khác (`#`, `$`, dấu nháy) giữ nguyên.
- **Restart lỗi:** giá trị đã ghi vào OpenBao rồi; chạy lệnh `kubectl rollout restart` in trong lỗi. Chạy lại `env unset` không restart, vì key đã bị xoá.
- **Sau khi nâng kit:** chạy `zenify infra up --local` một lần để cập nhật chart platform và policy OpenBao.
- **Xoá env:** `zenify infra rm <slug> --local --apply` xoá luôn đường KV và role của env. OpenBao đang không trả lời thì lệnh dừng trước khi xoá env, đợi pod `openbao-0` chạy rồi chạy lại.
