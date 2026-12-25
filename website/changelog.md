---
title: Changelog
---

# Changelog

Mỗi release một mục, viết cho người dùng kit, không phải danh sách commit. Mục của một bản được viết **trước khi tag**, trong PR docs của lần cắt release, theo [Cắt release cho zenify-kit](/guides/release#cắt-release-cho-zenify-kit). Workflow release từ chối tag chưa có mục ở đây, và dùng chính mục đó làm nội dung GitHub Release, nên trang này không thể cũ hơn bản đang phát hành.

Bản trước `v0.22.0`: xem [GitHub Releases](https://github.com/ZenifyAIContactCenter/zenify-kit/releases).

## v0.93.3

*2026-12-25*

- **Đặt `state` work item Plane chỉ còn bị chặn ở ZEN và OPS:** trước đây hook `plane-guard` từ chối `state` qua `workitem create/update` ở mọi project. Giờ hook tra project của lệnh gọi và chỉ chặn ở project do Zenie chuyển state (ZEN, OPS; dùng `item_move`); project khác đi theo đường ghi bình thường (hỏi trước, hoặc chạy luôn nếu bạn đặt `ZENIFY_PLANE_GUARD=write`). Thiếu hoặc sai `project_id`, hay không tra được project, thì vẫn bị chặn kèm lý do. Chế độ chỉ đọc không đổi. Xem [Plane cho agent](/guides/broker-client#plane-cho-agent). ([#500](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/500))

## v0.93.2

*2026-12-24*

- **Trang Chọn model thôi hướng dẫn bật advisor:** Anthropic ngừng hỗ trợ advisor trong Claude Code, tự tắt từ 5/1/2027 UTC với tài khoản subscription và Console. Đang bật thì gõ `/advisor off`; cần model mạnh hơn thì đổi `/model`, cần ý kiến thứ hai thì dùng `spec-reviewer` hoặc `/znf:review`. Bản này chỉ đổi tài liệu, lệnh và skill giữ nguyên như v0.93.1. Xem [Chọn model](/concepts/model-routing#advisor-native). ([#497](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/497))

## v0.93.1

*2026-12-22*

- **Phiên chính ghim Opus 5.6:** `zenify up` và `zenify ensure` ghi `"model": "claude-opus-5-6[1m]"` (Opus 5.6, 1M context) vào `settings.json` của workspace, thay cho `claude-opus-5-5[1m]`. Opus 5.6 bắt buộc lưu dữ liệu 30 ngày, nên org dùng Claude API với ZDR sẽ bị lỗi 400. `/model` hoặc `--model` theo từng phiên vẫn override được; quay lại bản cũ trong một phiên: `/model claude-opus-5-5[1m]`. Subagent vẫn là `sonnet`. Xem [Chọn model](/concepts/model-routing). ([#493](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/493))

## v0.93.0

*2026-12-21*

- **Máy dev nhận việc từ Zenie (seat cá nhân):** nhóm lệnh mới `zenify agent` (`register`, `serve`, `install`, `stop`, `status`, `pause`, `resume`). Máy đăng ký qua broker, mỗi việc chạy trong một phiên `claude --remote-control` (hiện trong app Claude) trên worktree riêng. Hook `zenify agent guard` chặn ghi ngoài worktree, push nhánh deploy và merge PR. Xem [Seat cá nhân](/guides/personal-seat). ([#479](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/479))
- **Biến `.env` của env k3s local đặt qua OpenBao:** lệnh mới `zenify infra env set|unset|ls`; giá trị nằm trong OpenBao trên devbox, kit tự restart app. App bật bằng `"openbaoEnv": true` trong `infra.json`, chỉ thêm khóa này sau khi cả team đã lên bản này. Xem [Devbox k3s cục bộ](/guides/local-k3s). ([#488](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/488))
- **Track đếm đủ lỗi Zenie, chặn đóng PR chưa qua ship:** báo cáo cuối ngày đếm cả lỗi Zenie chỉ nêu trong comment tổng kết. `zenify track end --pr` từ chối lượt chưa có dòng `ship`; cố ý bỏ qua thì thêm `--no-ship`. ([#489](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/489))
- **Bỏ bước hỏi khi ghi Plane, cho riêng mình:** đặt `ZENIFY_PLANE_GUARD=write` trong `env` của `~/.claude/settings.json` cá nhân thì thao tác ghi Plane qua MCP chạy không hỏi; đặt `state` vẫn bị chặn. Không đặt biến này ở settings workspace hay repo. Xem [Plane cho agent](/guides/broker-client#plane-cho-agent). ([#490](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/490))

## v0.92.0

*2026-12-14*

- **Repo khai báo check của mình, `ship` chạy đúng check đó:** `.claude/worktree.json` nhận khóa `checks` (mảng `{name, run, paths}`). Lệnh mới `zenify wt checks [--base] [--all]` in các check áp cho file đã đổi; `znf:ship` bước 2 dùng nó trước, repo không khai thì giữ cách cũ. lumi-agent là repo đầu tiên khai (ruff, basedpyright, pytest, semgrep). ([#481](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/481))
- **Review và db-perf hiểu Python:** reviewer có checklist Python/AI (chặn event loop, SSRF, prompt injection, chi phí LLM, `expire_on_commit`, bulk upsert). `zenify db-perf` quét SQLAlchemy, SQL thô và alembic `op.*`; khóa tùy chọn `large_tables` biến migration trên bảng lớn thành BLOCKING; miễn trừ bằng `# znf:db-perf-ok: <lý do>`. ([#482](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/482))
- **lumi vào contract gate qua registry hợp đồng:** khóa `gate.contracts` trong `worktree.json` trỏ tới file registry; lệnh mới `zenify gate contracts <resource>` liệt kê mọi repo ở đầu kia của một endpoint, Redis stream/key, enum hay env. Registry hỏng hoặc thiếu là lỗi, không bao giờ trả rỗng. ([#483](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/483))
- **Chế độ tự chạy không hỏi người nữa:** khi `ZNF_AUTONOMOUS=1`, hook mới `autonomous-guard` từ chối `AskUserQuestion` và chỉ sang dòng `Ruling:` hoặc `zenify await question`. Máy đã cài cần `zenify up --apply` để hook vào settings. ([#484](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/484))

## v0.91.0

*2026-12-11*

- **File web viết tay khai báo là `staticAssets`:** `.github/modules.json` nhận key `staticAssets` (mảng glob) cho file JS/CSS/HTML phục vụ nguyên trạng, không build (`.js .mjs .cjs .css .html .htm`). Các file này không thuộc module nào và không bị lint, nhưng vẫn được đếm: đuôi khác khớp glob báo `static-not-static`, khớp cả `staticAssets` lẫn `include` của module báo `overlap`, file `.js` nằm ngoài cả hai vẫn fail. `modules plan` không đổi. Trước đây phải khai một module `typescript-ratchet` giả kèm `package.json` rỗng. Xem [Module và gate code mới](/guides/modules). ([#474](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/474))

## v0.90.0

*2026-12-10*

- **Repo khai báo project Plane, kit tự tạo việc:** stanza tùy chọn `"plane": {"project": "AI", "labels": {"product": "lumi"}}` trong `.claude/worktree.json`. Khi `cook`/`fix` bắt đầu mà chưa có key, kit tạo việc trong project đó kèm label hai cấp (`product/lumi`), tạo label nếu thiếu. Lệnh mới `zenify plane auto` (fail-open, chỉ in key), `zenify plane declared`; `plane create` có thêm `--label`, `--json`, `--repo`. Stanza sai kiểu không làm `wt new` lỗi. Repo không khai báo giữ nguyên ZEN/OPS. Xem [Worktree theo slug](/concepts/worktree-per-slug). ([#464](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/464))
- **`wt` sweep không còn xoá worktree đang làm:** worktree chưa có commit riêng mà còn dưới 24 giờ, hoặc có thay đổi chưa commit, file untracked, hay `git status` lỗi, đều được giữ. Trước đây `wt new` của session khác coi worktree mới tạo là "đã merge" và gỡ mất. Worktree đã merge và sạch vẫn được dọn. ([#470](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/470))
- **Module chỉ nhận file đúng ngôn ngữ:** `zenify modules check` không cho module python nuốt file `.ts`/`.go` khớp glob của nó nữa; file chỉ có module khác ngôn ngữ khớp thì báo `wrong-language` kèm lệnh sửa. ([#471](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/471))

## v0.89.0

*2026-12-10*

- **Module và gate code mới:** lệnh `zenify modules check|plan|render` và `zenify module add` đọc manifest `.github/modules.json`: mỗi file code thuộc đúng một module, mỗi module khai lockfile, `AGENTS.md`/`CLAUDE.md` (≤ 8 KiB), ngoại lệ có hạn. `modules plan --base <ref> --json` cho CI biết module nào bị đổi và chạy bước nào. Config sinh từ profile bị so từng byte, sửa tay là đỏ. Xem [Module và gate code mới](/guides/modules). ([#466](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/466))
- **`zenify module new` dựng module strict:** catalog profile `*-strict` và `*-ratchet` cho python, typescript, go, shell; lệnh `module new <path> --lang <ngôn ngữ>` tạo module đã có config gate nghiêm ngặt, `AGENTS.md`, một test chạy được, lockfile và dòng manifest. Mọi tool ghim version; `# noqa`, `eslint-disable` thiếu lý do, `pragma: no cover` và các file đổi cách đo bị chặn. Xem [Module strict](/guides/strict-modules). ([#467](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/467))
- **Gate kit không còn chặn nhầm diff Python:** ui-verify không coi `svc_comment_review/`, `views/x.py` là UI; db-perf bỏ qua file `.py` và nói rõ "không áp dụng"; review tier đọc `.github/risk-paths.json` ở base và coi `alembic/` là vùng nhạy cảm; `mechanical-gate` chạy lớp tĩnh Python cả khi ship đã chạy lint. ([#465](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/465))
- **Ngữ cảnh repo nạp từ lần chạm đầu:** session mở ở root workspace giờ được gắn `CLAUDE.md` và danh sách skill của repo ở tool call đầu tiên chạm `repos/<r>/` (cả `git show`, `git grep`, Bash), một lần cho mỗi agent và repo. ([#463](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/463))
- **Agent verify trên env devbox:** feature `infra` (`zenify feature infra on|off`), lệnh `zenify infra target` chọn chỗ verify; `znf:run` deploy worktree lên env local thay vì dựng dev server khi feature bật. ([#459](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/459))
- **e2e và visual trên env local:** `zenify e2e login|run` và `zenify visual check --base-url` nhận domain env local; `infra deploy` ghi file tài khoản 6 role cho agent đăng nhập. ([#461](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/461))

## v0.88.1

*2026-12-04*

- **Spinner không còn tràn màn hình:** dòng trạng thái của `zenify infra up` (và mọi lệnh có spinner) dài hơn chiều rộng terminal, ví dụ cảnh báo `scan: skipping ...` kèm đuôi log, trước đây bị xuống dòng và in lại hàng trăm bản sao. Giờ dòng luôn nằm trên một hàng, phần dư cắt thành `…`; log đầy đủ vẫn ở `~/.zenify/infra/logs/`. ([#455](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/455))

## v0.88.0

*2026-12-04*

- **Mở env devbox từ laptop:** Traefik trên devbox giờ nghe cổng 80/443 của mọi địa chỉ, nên máy trong LAN gọi được env qua IP devbox. `zenify infra up --remote` có thêm bước cuối `laptop` (chạy cả khi `up` lỗi một phần): ghi một block `# BEGIN/END zenify devbox <tên>` vào `/etc/hosts` của laptop, trỏ các host của env (`web.zenify.test`, ...) về IP devbox, và cho laptop tin CA của devbox dưới tên riêng từng devbox. Kho CA chọn theo distro: Arch/Omarchy, Fedora, Debian/Ubuntu. Chrome và mọi profile Firefox được thêm CA khi có `certutil`; trên Debian/Ubuntu bắt buộc có `certutil`. Mật khẩu sudo chỉ hỏi khi có gì cần đổi. Host đã trỏ về devbox khác thì bước dừng và nhắc đặt domain riêng. Chỉ laptop Linux được cấu hình, hệ khác chỉ in các dòng hosts cần thêm tay. Laptop cũng cần cập nhật lên bản này. Xem [Devbox k3s cục bộ](/guides/local-k3s#cai-tu-laptop). ([#444](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/444))
- **Cache design Figma trên máy:** skill mới `/znf:figma-pull <link…> [--refresh] [--deep]` lấy dữ liệu một node Figma một lần rồi lưu ở `~/.zenify/cache/figma/`; `/cook` và implementer đọc cache trước, chỉ gọi `zenify-figma` cho phần còn thiếu, nên chạy lại không tốn lượt gọi Figma. `zenify figma status` cho biết node đã có trong cache chưa (`hit`, `partial`, `miss`). Xem [cook](/workflows/cook). ([#449](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/449))
- **`infra up --remote` mang secret build từ laptop sang devbox:** bước mới `build-secrets` lấy giá trị các secret build khai trong `infra.json` (ví dụ token BullMQ Pro) từ env hoặc kit env store của máy chạy lệnh rồi gửi sang devbox qua stdin ssh; giá trị không nằm trong argv hay output, file tạm bị xoá sau khi dùng. Token đúng trên laptop giờ thắng token cũ còn trên devbox. Xem [Devbox k3s cục bộ](/guides/local-k3s#cai-tu-laptop). ([#450](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/450))

## v0.87.0

*2026-12-03*

- **`zenify await data-write --command-file`:** agent chạy tự động giờ ghi lệnh mà lead cần chạy vào một file rồi truyền `--command-file <đường dẫn>`, thay cho `--command` trên dòng Bash, vì dòng Bash chứa `data run --prd --write` bị chặn trên worker. Cờ này chỉ dùng với `data-write`, đúng một trong `--command` hoặc `--command-file`, file tối đa 8 KiB. `--command` vẫn dùng được như cũ. Lần chạy `--prd --write` dưới role agent bị từ chối thì in gợi ý ghi lệnh vào file. Xem [Chạy tự động](/guides/autonomous). ([#442](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/442))
- **Hotfix tự động: fix forward không còn là điểm dừng:** khi bước 4 của `hotfix` chọn fix forward, agent mở PR vào base hotfix (chưa deploy gì) và ghi `Ruling:`, thân PR nêu rõ là fix forward và khuyến nghị revert. Revert hoặc tắt vẫn dừng chờ người duyệt. Xem [Chạy tự động](/guides/autonomous). ([#442](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/442))

## v0.86.0

*2026-12-03*

- **Chọn image cần build khi dựng devbox:** `zenify infra up` quét xong thì hỏi build `Basic` (repo mà app của profile đang chạy dùng, ví dụ `core` là be, hub, web), `Full` (mọi image, như trước) hoặc `Custom` (tick từng repo, `Basic` tick sẵn). `--only <repo>` (lặp được) bỏ qua câu hỏi; không có terminal thì build hết như trước. Base image và seed luôn được build. App không được chọn mà đang chạy thì giữ image cũ, chưa chạy thì không bật, và không làm lệnh thoát lỗi. Lệnh chạy lại mà `up` in ra kèm `--only` theo lựa chọn vừa dùng. `infra.json` giờ cho nhiều base dùng chung một repo (ví dụ `base-spa` và `base-node` cùng từ `zenify-ci`), miễn repo đó không được app hay seed deploy. Xem [Devbox k3s cục bộ](/guides/local-k3s). ([#439](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/439))
- **`/cook` đọc design Figma:** việc có link Figma thì Step 1 đọc nhẹ design (cấu trúc node, ảnh chụp) qua `zenify-figma`. Spec ghi dòng `**Design:**`, plan gắn node cho task giao diện, implementer đọc chi tiết đúng node đó. Chưa có server, chưa đăng nhập hoặc hết lượt gọi thì agent báo cách bật rồi đi tiếp, không đoán giao diện. Xem [cook](/workflows/cook). ([#436](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/436))
- **`/scout` chỉ quét repo cần quét:** thay đổi chỉ nằm trong một repo (một màn hình mobile, một component web) thì scout chỉ pin repo đó, không quét cả danh sách repo backend của `/gate` nữa. Thứ dùng chung giữa các service vẫn quét đủ. Xem [cook](/workflows/cook). ([#437](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/437))

## v0.85.0

*2026-12-02*

- **MCP Figma cho mọi dev:** `zenify up --apply` đăng ký thêm `zenify-figma` (`-s local`), trỏ tới MCP chính thức `https://mcp.figma.com/mcp`, không qua broker. Mỗi dev tự đăng nhập Figma trong `/mcp`; trạng thái `Needs authentication` trước lần đăng nhập đầu là bình thường. Tool đọc được allow sẵn, tool ghi vẫn hỏi quyền. Entry `zenify-figma` bạn tự cấu hình với URL hoặc type khác được giữ nguyên; `zenify down` gỡ bản của kit. Xem [Onboard workspace](/guides/onboard-workspace). ([#433](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/433))
- **Trace một id qua cả server lẫn client:** khi bạn đưa id cuộc gọi, session hay request, agent tra log server và PostHog Logs của client trong cùng một lượt, kể cả khi bạn không nói "mobile", và không kết luận thiết bị đã làm gì chỉ từ log server. Xem [Quan sát và an toàn](/guides/observe-and-safety). ([#430](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/430))
- **Track: issue GitHub và work item Plane quay lại backlog:** việc lấy chúng kết thúc mà issue hay work item vẫn mở thì mục hiện lại trong tab Backlog và `track start --from` lấy lại được. Thời gian thực của daily plan không còn đếm trùng khi một mục được lấy nhiều lần. Xem [Track pane](/guides/track-pane). ([#432](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/432))

## v0.84.0

*2026-12-01*

- **Dựng devbox từ laptop:** `zenify infra up --remote [<tên>]` chạy trên laptop, qua SSH chuẩn bị một devbox Ubuntu/Debian trắng rồi chạy `zenify infra up --local` trên đó, log hiện thẳng trên terminal laptop. Lần đầu lệnh hỏi host, user, port, SSH key và lưu vào `~/.zenify/devices.json` (không lưu mật khẩu). Các bước tự làm, có rồi thì bỏ qua: ghi sudoers không mật khẩu (hỏi y/N, sudo hỏi mật khẩu một lần), cài tool thiếu bằng apt (`gh` từ repo chính thức `cli.github.com`), cài zenify cùng version với laptop, đăng nhập gh bằng token của laptop, kiểm devbox clone được GitHub qua SSH, onboard workspace bằng `zenify up`. Các cờ `--profile`, `--chart-ref`, `--ref`, `--verbose` được chuyển nguyên sang devbox; `--remote-workspace` đổi thư mục workspace khi devbox chưa có. Điều kiện: devbox đăng nhập SSH bằng key và tự có SSH key GitHub. Xem [Devbox k3s cục bộ](/guides/local-k3s#cai-tu-laptop). ([#426](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/426))

## v0.83.0

*2026-11-27*

- **Devbox k3s cục bộ bằng một lệnh:** `zenify infra up --local` dựng k3s, ArgoCD, CoreDNS riêng, CA nội bộ (HTTPS), registry và buildkitd trên máy dev, rồi build từ code và deploy env `base` giống dev-N/preview ở `*.zenify.test` (web, be, hub, ...). Lệnh quét `repos/*` của workspace, build mọi repo có `Dockerfile` ở base ref (mỗi image một bước, image lỗi không dừng lệnh, cuối lệnh in bảng `OK|FAIL|SKIP`), deploy phần build được; chạy lại chỉ build phần còn thiếu. `--profile full` dựng đủ bộ app của preview (es, monstache, chatting, notification, message-hub, ott-gateway, worker be/hub); máy cần 12 GB RAM cho `core`, 16 GB cho `full`. `zenify infra show --local` in URL, tài khoản seed và mật khẩu ArgoCD; `zenify infra down --local --purge --apply` gỡ sạch. Cấu hình workspace nằm ở `infra.json` trong knowledge store. Xem [Devbox k3s cục bộ](/guides/local-k3s). ([#416](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/416))
- **Skill `znf:react-native-patterns`:** code React Native được route sang skill riêng (cấu trúc màn hình, cỡ chữ theo HIG / Material 3) thay vì dùng chung `react-patterns`. Xem [Namespace znf](/concepts/znf-namespace). ([#417](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/417))
- **`wt new` với worktree sparse không init submodule:** tắt `submodule.recurse` trong worktree đó, nên `git checkout`/`pull` không còn lỗi vì submodule chưa có. ([#421](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/421))

## v0.82.1

*2026-11-26*

- **Hotfix lớn không còn chờ lead duyệt ở chế độ tự động:** khi hotfix đổi quá 3 file hoặc `/gate` báo tài nguyên dùng chung (bước 9 của `hotfix`), worker không gửi `zenify await irreversible` nữa mà ghi `Ruling:` rồi mở PR vào base hotfix. Phần Rủi ro của PR ghi số file, kết quả `/gate` và khuyến nghị revert. Mở PR chưa deploy gì, merge vẫn do người quyết. Hotfix chạy tay vẫn hỏi như cũ.

## v0.82.0

*2026-11-25*

- **`zenify await question` nhận `audience: "reporter"`:** ngoài `business` và `technical`, câu hỏi giờ có thể gửi cho chính người đã báo việc (vd các bước tự xử lý khi lỗi do Zalo, Facebook hay trình duyệt của khách). Host (Zenie) chọn người nhận; giá trị khác vẫn bị từ chối với mã 2. Xem [Chế độ không người](/guides/autonomous).

## v0.81.0

*2026-11-25*

- **Agent chuyển trạng thái việc qua Zenie, bạn duyệt từng lần:** kit thêm luật ask cho `mcp__zenify-zenie__item_move`, nên mỗi lần agent chuyển việc ZEN/OPS (Todo, In Progress, Done, Cancelled…) Claude Code đều hỏi bạn trước, kể cả khi bạn đã cho phép mọi tool của `zenify-zenie`. Zenie kiểm quyền và trạng thái rồi đồng bộ Plane. Tool chỉ xuất hiện khi Zenie bật cờ `ZENIE_MCP_ITEM_MOVE`; trước đó agent vẫn nhờ bạn kéo thẻ. Hook `plane-guard` vẫn chặn đặt state qua `zenify-plane`, giờ lời chặn chỉ agent sang `item_move`. Chạy `zenify up --apply` để nhận luật ask. Xem [Broker client](/guides/broker-client). ([#409](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/409))

## v0.80.0

*2026-11-25*

- **Skill đọc việc Plane qua MCP trước khi làm:** `/znf:cook`, `/znf:fix` và `/znf:hotfix` nhận prompt có key `ZEN-<n>` hoặc `OPS-<n>` thì đọc việc đó trước khi viết spec, chẩn đoán hay `wt new`: việc ZEN đọc bằng `item_read` của Zenie, việc OPS (hoặc khi `item_read` lỗi hay chưa gắn) đọc bằng MCP Plane cả mô tả lẫn comment. Prompt bạn dán chỉ cần lệnh, key và tiêu đề (vd `/znf:cook ZEN-<n> <tiêu đề>`), không cần link Plane. Không tool nào gắn thì skill làm theo prompt và không tự bịa nội dung việc. Xem [Một worktree cho mỗi slug](/concepts/worktree-per-slug). ([#407](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/407))
- **`wt rm` dọn Xcode DerivedData:** trên macOS, `wt rm` và `wt sweep` xoá thư mục DerivedData (vài GB) mà Xcode tạo cho worktree vừa xoá, giữ nguyên thư mục của checkout chính và worktree khác. Xem [Một worktree cho mỗi slug](/concepts/worktree-per-slug). ([#404](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/404))
- **Overlay thêm được repo riêng của workspace:** `.zenify-overlay.yaml` trước chỉ đổi được `path` của repo kit đã biết; giờ một mục có `name` mà kit chưa có, kèm `url` và `path`, được thêm làm repo mới (vd repo app mobile chỉ team bạn dùng). Mục trùng tên vẫn chỉ đổi `path`, mục lạ không có `url` vẫn bị bỏ qua. Xem [Bố cục workspace](/concepts/workspace-layout). ([#394](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/394))

## v0.79.1

*2026-11-23*

- **Track pane không còn làm Plane trả 429:** `zenify track stats` (pane, hook đầu phiên, mọi session) không còn gọi Plane dồn dập. Chỉ một tiến trình làm mới backlog tại một thời điểm, các phiên khác đọc cache. Plane hoặc GitHub lỗi thì backlog giữ dữ liệu tốt gần nhất của nguồn đó và chờ theo `X-RateLimit-Reset`/`Retry-After` (tối đa 15 phút) trước khi gọi lại, kể cả với `--force`; lỗi vẫn hiện ở `planeError`/`ghError`. Danh sách state của mỗi project Plane được cache 24 giờ, nên mỗi lần làm mới bớt một request mỗi project. Xem [Track pane](/guides/track-pane). ([#403](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/403))

## v0.79.0

*2026-11-23*

- **Slot deps cache đặt theo tên remote:** `wt new`, `wt cache get` và `wt cache put` đặt tên slot theo tên repo trong remote `origin` (vd `contact-center-be`), không theo tên thư mục checkout nữa. Nhờ vậy checkout có tên thư mục khác vẫn dùng chung slot do bản refresh hằng đêm tạo ra. Nếu thư mục checkout của bạn đặt tên khác tên repo, `wt new` đầu tiên sau khi nâng cấp sẽ trượt cache một lần. Slot cũ đặt theo tên thư mục không bị dọn tự động, bạn có thể xoá tay trong thư mục cache. Xem [`zenify wt cache get`](/reference/cli/zenify_wt_cache_get). ([#399](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/399))
- **`deps: symlink` tự nạp từ cache:** khi checkout chính chưa có `node_modules`, `wt new` lấy cây khớp `package-lock.json` từ deps cache trước rồi mới symlink, thay vì báo lỗi bắt bạn tự cài. Hai `wt new` chạy cùng lúc không đè cây của nhau. Xem [Onboard workspace](/guides/onboard-workspace). ([#399](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/399))
- **`zenify ensure` cài shim `wt` và `pm`:** `zenify ensure --workspace <dir>` (dùng ở máy không chạy `zenify up`, vd worker Zenie) đặt shim `wt`/`pm` vào `~/.local/bin`, không đè file bạn tự tạo. Lỗi cài shim chỉ in cảnh báo. Xem [Định tuyến model](/concepts/model-routing). ([#399](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/399))
- **`zenify hotfix baseref` không cần đối số:** chạy trong repo thì lệnh tự lấy repo chứa thư mục hiện tại. Ngoài repo git thì báo lỗi kèm gợi ý truyền `<repoPath>`. Xem [Hotfix](/workflows/hotfix) và [`zenify hotfix baseref`](/reference/cli/zenify_hotfix_baseref). ([#399](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/399))

## v0.78.0

*2026-11-22*

- **Thư mục store mới `agent-memory`:** knowledge store có thêm thư mục `agent-memory/`, nơi worker Zenie lưu memory nghề nghiệp (bài học rút ra sau mỗi task, gộp tự động sau khi kiểm tra). Kit coi nó là thư mục store như `specs` hay `plans`: `zenify docs sync` đồng bộ nó, view `docs/` có symlink tới nó, và write-guard cho phép ghi vào đó. Bạn không cần làm gì. Xem [Bố cục workspace](/concepts/workspace-layout) và [Knowledge store](/concepts/knowledge-store). ([#396](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/396))

## v0.77.0

*2026-11-20*

- **Engine review mặc định mới `agent+project`:** `/znf:ship` review bằng Claude trước (vòng sửa như `agent`); Claude sạch thì gửi cả nhánh cho reviewer mà dòng `Pre-PR review:` trong `CLAUDE.md` khai báo, theo đúng thứ tự commit, note-commit release, push và vòng sửa của engine `project`, rồi mở PR trên commit đã review. Board có hai dòng review. Stacked PR cũng vậy: mọi lớp được push và review bởi project từ dưới lên trước khi stack PR mở. Đường `project` không chạy được thì ship không review lại toàn bộ bằng Claude (chỉ soát lại một lượt phần đã đổi sau lượt Claude, như file hook sửa lúc commit, commit sau khi chạy lại kiểm tra và phần sửa của các vòng `project`; không đổi gì thì thôi), ghi `project bỏ qua: <lý do>` và mở PR như `agent`. `ZNF_REVIEWER` chưa đặt cũng là `agent+project`. Project không khai `Pre-PR review:` thì chạy đúng như `agent` (trong phiên Codex là `codex`). `zenify up` seed `agent+project`, và workspace đang giữ `agent` (kể cả giá trị bạn tự đặt bằng kit cũ) được chuyển một lần, ở lần đầu bản kit mới chạy trong workspace; quay lại bằng `zenify reviewer set agent`, giá trị đặt bằng lệnh này không bị chuyển. Nếu trước khi nâng cấp bạn đã cố ý đặt `agent`, chạy lại `zenify reviewer set agent` một lần sau khi nâng cấp. Xem [Review và gate](/guides/review-and-gates) và [Zenie review trên PR](/guides/zenie-review#review-truoc-khi-mo-pr).

## v0.76.0

*2026-11-20*

- **Track bật mặc định, pane tắt mặc định:** workspace chưa từng đặt key `track` giờ có track bật (`zenify feature` in `track on`); ai đã tắt tường minh (`track: false`) vẫn giữ tắt, tắt bằng `zenify feature track off`. Dòng `Track pane` trong `/config` mặc định là `off` (không mở pane, không có `/track-pane`); muốn pane thì đặt `command` hoặc `auto`. Lần đầu track bật, tip dưới prompt mời onboard. Xem [Bật và tắt](/guides/track-pane#bật-và-tắt). ([#389](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/389), [issue #388](https://github.com/ZenifyAIContactCenter/zenify-kit/issues/388))
- **Dữ liệu feedback loop:** `zenify track end --ledger` chép ledger SDD sang `.zenify/track/ledgers/<id>.md`. Trong chu kỳ stats có gọi gh, kit chụp một lần dữ liệu review của PR đã merge (comment bot, thread review, commit) vào `.zenify/track/reviews/<owner>__<repo>__<n>.json`: chỉ PR github.com merge trong 14 ngày, mới nhất trước, tối đa 5 PR mỗi chu kỳ; lỗi riêng của PR thử lại tối đa 3 lần, lỗi mạng hoặc thiếu gh không tính; lỗi chụp không bao giờ làm stats lỗi. close-day dọn hai thư mục này sau 14 ngày. ([#389](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/389), [issue #388](https://github.com/ZenifyAIContactCenter/zenify-kit/issues/388))
- **Mục Feedback cuối ngày và agent `kaizen`:** bật dòng `Track feedback` trong `/config` (`zenify feature track.feedback on`, mặc định tắt) thì báo cáo close-day của ngày có PR merge có thêm `## Feedback`: mỗi PR kèm review nội bộ, ledger, review bot, review người và các tín hiệu `escaped:`, `estimate miss:`, `parked:`, `ruling:`. Agent mới [`znf:kaizen`](/reference/agents/kaizen) (opus, chỉ đọc) đọc mục này và đưa tối đa 3 đề xuất cải tiến kit có bằng chứng; bạn chọn, mục chọn vào backlog với tiền tố `feedback:`, mọi quyết định ghi vào `.zenify/track/feedback.md` để không đề xuất lại cái đã từ chối. Xem [Feedback cho kit](/guides/track-pane#feedback-cho-kit). ([#389](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/389), [issue #388](https://github.com/ZenifyAIContactCenter/zenify-kit/issues/388))
- **Tip mới:** chưa có plan hôm nay thì tip gợi ý gõ "plan my day"; khi `Track feedback` đang tắt, tip này xoay vòng 10 phút với tip mời bật feedback. Xem [Tip dưới prompt](/guides/track-pane#tip-dưới-prompt). ([#389](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/389), [issue #388](https://github.com/ZenifyAIContactCenter/zenify-kit/issues/388))
- **Backlog gộp finding SDD theo ledger:** mỗi ledger SDD là một dòng backlog (`<plan>: N SDD finding`) thay vì mỗi finding một dòng; plan trong ngày vẫn nhận mã từng finding. Xem [Backlog](/guides/track-pane#backlog). ([#385](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/385))
- **Sửa:** bật lại track sau hơn 24 giờ tắt giờ ghi lại trạng thái tab ngay cả khi trạng thái không đổi ([#383](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/383)); báo động "sửa trên nhánh deploy" không còn bắn vì thư mục `.worktrees/` chưa gitignore ([#384](https://github.com/ZenifyAIContactCenter/zenify-kit/pull/384)).

## v0.75.0

*2026-11-20*

- **Review trước khi mở PR bằng reviewer của project:** engine review mới `project` (`zenify reviewer set project`, hoặc dòng `Reviewer` trong `/config`). Khi `CLAUDE.md` có dòng `Pre-PR review:` nêu tool gửi review và tool chờ kết quả, `/znf:ship` commit, ghi note-commit release và push nhánh feature trước bước review, gửi nhánh cho reviewer của project, chờ tối đa 30 phút, đưa lỗi vào vòng sửa (mỗi vòng push rồi gửi lại; lỗi sai decline trong lần gửi kế tiếp), và mở PR đúng trên commit đã review. Không có dòng đó thì `zenify reviewer` in `agent (không có dòng Pre-PR review)`; tool thiếu, lỗi hoặc hết giờ thì review bằng agent và board ghi `project→agent: <lý do>`. Mặc định vẫn là `agent`. Xem [Review và gate](/guides/review-and-gates) và [Zenie review trên PR](/guides/zenie-review#review-truoc-khi-mo-pr).

## v0.74.0

*2026-11-19*

- **Câu hỏi của phiên tự động có đủ bối cảnh cho BA:** `zenify await question --questions` nhận khuôn mới: `situation` (bối cảnh viết bằng lời nghiệp vụ, tối đa 600 ký tự), mỗi phương án là `{label, detail, consequence}` (label tối đa 24 ký tự, hai trường sau tối đa 200), `recommended` bắt buộc, `default_if_silent` (phương án áp dụng khi hết hạn mà không ai trả lời, hoặc `null`) và `audience`. Câu hỏi thiếu `recommended` hoặc vượt độ dài thì bị từ chối kèm lý do. Luật autonomous đổi thành "quyết trước, hỏi sau": tìm được thì tự tìm, có phương án an toàn thì tự chọn và ghi `Assumption:` vào ship pack và PR, chỉ hỏi khi còn lại, mỗi lượt đúng một câu. Xem [Chế độ không người](/guides/autonomous) và [`zenify await`](/reference/cli/zenify_await).
- **Pane track vẽ biểu đồ:** tab Today, Estimate và Quality hiển thị bằng bar và sparkline (việc xong theo loại, phút làm theo giờ, thời gian chờ bạn, token theo model, tỉ lệ hit, findings theo mức). Tip chuyển xuống một dòng xám in nghiêng dưới prompt. `zenify track stats --json` có thêm `kitUpdate`. Xem [Pane track](/guides/track-pane).
- **Nhận mã việc OPS:** `wt new` với slug `ops-<n>-…` chuyển việc `OPS-<n>` sang In Progress và gán người làm, như `zen-<n>`. Dòng `**Việc Plane:**`, slug và title PR nhận cả mã ZEN lẫn OPS. Xem [`zenify wt new`](/reference/cli/zenify_wt_new).

## v0.73.0

*2026-11-18*

- **Thang S/M/L của track học từ chính est:** mỗi mốc là p90 wall time của 60 việc gần nhất được chấm đúng size đó (cộng 1 phút); size có dưới 5 việc giữ mặc định 15/45/120, mốc luôn tăng dần. Mỗi loại cook/fix/hotfix có thang riêng (`scaleByKind` trong `zenify track stats --json`) và hit/under/over của loại đó đo theo thang của nó; thang chung `scale` vẫn dùng cho chân trang, daily plan và báo cáo ngày. Việc bắt đầu và kết thúc khác ngày (giờ local) không còn góp vào thang, Estimate hay hit của báo cáo ngày. Lưu ý: hit giờ đo độ nhất quán với cách chấm của chính bạn (việc S phần lớn tự trúng), không phải độ chính xác tuyệt đối; tín hiệu đáng xem là `over`, tức việc chấm M/L mà xong dưới mốc S. Xem [Pane track](/guides/track-pane).
- **`close-day` dọn `live/`:** `zenify track close-day` xoá `live/<session>.beat` và `live/<session>.json` của session có file mới nhất quá 1 ngày; trước đây các file này không bao giờ bị xoá. Tab đang mở (beat mới) giữ nguyên file. Xem [Chốt sổ hằng ngày](/guides/track-pane#chốt-sổ-hằng-ngày).

## v0.72.1

*2026-11-17*

- **`docs sync` không còn kẹt vì dòng trạng thái spec:** `wt sweep` (qua `docs sweep --apply`) giờ kéo store mới nhất trước khi ghi dòng `**Trạng thái:**` của spec; không kéo được hoặc store đang có thay đổi chưa commit thì lượt sweep chỉ chạy thử, không ghi. Nếu rebase của `zenify docs sync` xung đột ở một commit chỉ gồm các dòng trạng thái do sweep ghi, commit đó bị bỏ, bên remote thắng, và note ghi sha đã bỏ; xung đột ở nội dung khác vẫn hủy rebase và giữ nguyên commit local như trước. Trước đây một lần xung đột như vậy làm store kẹt mãi, mỗi lượt sync đều lỗi. Xem [Knowledge store](/concepts/knowledge-store).

## v0.72.0

*2026-11-17*

- **`wt new --variant` chọn kiểu checkout:** repo khai `defaultVariant` và `variants` trong `.claude/worktree.json` thì `wt new` dựng worktree theo variant đó: `sparseExclude` ẩn đường dẫn chỉ trong worktree (checkout chính giữ nguyên), `submodules` được init, `setup` chạy sau khi cài deps. Ví dụ repo app mobile có bản `js` ẩn `android/` và `ios/`, bản `native` checkout đầy đủ rồi `pod install`. Repo không khai gì thì checkout đầy đủ như cũ. Xem [Worktree theo slug](/concepts/worktree-per-slug) và [`zenify wt new`](/reference/cli/zenify_wt_new).
- **`review_wait` không còn bị cắt ở giây 60:** `zenify up --apply` đăng ký `zenify-zenie` với `"timeout": 960000`, và gỡ rồi đăng ký lại entry cũ thiếu timeout. Trước đây Claude Code cắt mọi request MCP HTTP ở giây 60 nên `/znf:pr-review` rơi về đường comment. Sau khi nâng cấp, chạy `zenify up --apply` rồi mở lại Claude Code; `claude mcp get zenify-zenie` phải in `Timeout: 960000ms`. Xem [Broker client](/guides/broker-client).
- **`--workspace .` luôn là thư mục hiện tại:** chạy từ thư mục con thì lấy chính thư mục con, không bao giờ rơi về `~/.zenify/workspace`. Chỉ khi bỏ trống cờ, kit mới dò ngược tìm `.zenify/manifest.json`. Xem [Quickstart](/getting-started/quickstart).

## v0.71.1

*2026-11-17*

- **Cache deps nhận cây có optional bị bỏ theo nền tảng:** `wt new` và `zenify wt cache put` không còn coi là "chưa khớp lockfile" khi thiếu một gói optional mà root và mọi gói đã cài đều không cần tới, ví dụ các gói `@emnapi/*`, `@napi-rs/wasm-runtime` chỉ treo dưới binding wasm32 đã bị loại trên máy này. Thiếu một optional mà gói đã cài vẫn cần (như binary nền tảng của esbuild) thì vẫn bị coi là lệch và `npm ci` lại. Repo như contact-center-hub giờ vào được cache thay vì `npm ci` lại mỗi lần. Xem [Onboard workspace](/guides/onboard-workspace).

## v0.71.0

*2026-11-16*

- **UI verify chạy không người dùng feature map:** repo khai `.znf/features/*.md` (Route, Role, Tới đó, Chứng minh, File liên quan) cho từng màn. Ship đưa các map này cho verifier, verifier chọn mục khớp file đã đổi rồi tự đăng nhập, đi tới màn và kiểm theo `Chứng minh`. Màn chưa có mục thì verifier đề xuất một mục mới. Xem [Kiểm thử UI](/workflows/ui-testing).
- **Kiểm request mạng trong UI verify:** `zenify browser` cho thêm `requests` và `request <n>`, để `Chứng minh` có thể là điều kiện trên request (ví dụ không có 5xx tới một endpoint). Báo cáo chỉ ghi method, đường dẫn và status, không chép header, cookie hay token.
- **Verdict FAIL không còn qua gate:** verifier ghi screen hỏng bằng `--verdict fail`, nên `zenify ui-verify check` ra `required`. Muốn chấp nhận lệch thì thêm comment `znf:ui-verify-ok: <lý do>` vào một file nguồn đã đổi. Xem [Kiểm thử UI](/workflows/ui-testing).
- **Hạ tầng hỏng không còn thành câu hỏi cho dev:** ở chế độ không người, khi không dựng được app để kiểm UI (cài deps lỗi, build hết bộ nhớ, login lỗi…), agent ghi `zenify ui-verify blocked --reason <mã> --repo <worktree web>` và vẫn mở PR kèm cảnh báo UI chưa kiểm. Host nhận trạng thái qua `ZNF_UI_STATUS_FILE` để báo admin. Xem [Chế độ không người](/guides/autonomous#ui).
- **Cache deps dùng chung với máy không chạy `wt new`:** `zenify wt cache put` và `zenify wt cache get` ghi và đọc cùng slot cache mà `wt new` dùng (khoá theo lockfile và Node ABI/platform/arch), nên sandbox worker dùng lại được `node_modules` đã cài. Xem [Onboard workspace](/guides/onboard-workspace).

## v0.70.0

*2026-11-16*

- **PR chỉ mở qua `/znf:ship`:** quy tắc làm việc của agent giờ ghi rõ mỗi PR phải qua một lượt `/znf:ship`, kể cả khi subagent làm song song nhiều PR. Không còn tự `gh pr create` để bỏ qua review và gate. Xem [Ship](/workflows/ship).
- **`zenify track end --pr` cảnh báo khi PR chưa qua ship:** nếu lượt track chưa có dòng `ship`, lệnh in cảnh báo `has no ship row` ra stderr. Dòng `end` vẫn được ghi, kết quả lệnh không đổi. Xem [Track pane](/guides/track-pane).
- **Ước lượng không còn bị vòng sửa sau làm lệch:** một lượt quay lại sửa PR mà lượt khác đã kết thúc trước sẽ không được tính vào thang S/M/L và tab Estimate, nhưng vẫn được đếm ở Today. Khi chốt ngày, các lượt cùng một PR được archive cùng nhau.

## v0.69.0

*2026-11-13*

- **Skill mới `/znf:pr-review`:** vòng xử lý review của bot sau khi mở PR tách khỏi ship thành skill riêng. Ship vẫn tự gọi nó sau `gh pr create`; bạn cũng gọi tay được trên một PR có sẵn: `/znf:pr-review <số PR hoặc link>`. Skill đọc lại code trước khi sửa, finding sai thì decline kèm bằng chứng; decline gửi kèm một lần push không tính thêm vòng. Xem [`pr-review`](/reference/skills/pr-review).
- **Trao đổi với bot qua tool khi project khai báo:** dòng `PR review check:` có thể nêu tên tool để chờ, decline và chấm lại; khi phiên có đủ các tool đó, skill không đăng gì lên PR. Thiếu tool thì dùng comment như trước, và sau mỗi lần push skill trả lời các review thread đã xử lý, resolve thread do bot mở (thread do người mở chỉ trả lời). Xem [Ship](/workflows/ship).
- **Lệnh merge chỉ in khi review đã xanh:** `/znf:ci-watch` và `/znf:pr-review` chỉ in lệnh `gh pr merge` khi check review khai báo đã xanh trên commit cuối của PR; chưa xanh thì chỉ báo URL.

## v0.68.0

*2026-11-13*

- **Daily plan không lấy việc đang chạy ở tab khác:** khi lập plan hôm nay, việc nào đang chạy ở một tab Claude Code khác còn mở thì không vào plan; agent in mục "Đang ở tab khác" kèm tên tab để bạn sang đó làm, rồi plan phần còn lại. `zenify track stats --brief` có thêm list `elsewhere`. Xem [Track pane](/guides/track-pane#daily-plan).

## v0.67.1

*2026-11-12*

- **Track pane không còn báo lỗi khi tải stats lâu:** status line hết báo `⚠ track error: … still running after 20000ms`. Số liệu được tải ở nền: trong lúc `zenify track stats` chạy (có thể lâu khi phải hỏi `gh` từng PR đang mở), pane và status line vẫn hiện số liệu cũ; nếu quá 1s thì status line có thêm dấu `⟳` ở đầu, xong thì tự cập nhật. Chỉ báo lỗi khi lần chạy hỏng hoặc quá 2 phút. Xem [Track pane](/guides/track-pane#status-line).

## v0.67.0

*2026-11-12*

- **MCP `zenify-zenie`:** `zenify up --apply` đăng ký thêm MCP thứ ba qua broker, nối Claude Code với Zenie dưới danh tính GitHub của bạn, chỉ đọc. `review_wait` chờ Zenie review xong đúng commit của PR rồi trả điểm và các finding còn mở, nên agent không phải tự poll sau khi push; kèm `pr_review`, `pr_review_history`, `item_prs` và các tool tra việc, sản phẩm, lỗi mà Zenie đang bật cho bạn. Login chưa gắn với Zenie thì nhắn Zenie trên Telegram để gắn. Xem [Zenie cho agent](/guides/broker-client#zenie-cho-agent).
- **Việc Plane ghi một lần, slug theo mã việc:** khi nhận một việc Plane (ví dụ "sửa ZEN-250"), `/znf:cook` ghi dòng `**Việc Plane:**` vào spec/plan, còn `/znf:fix` ghi vào `## Intent` trước `wt new`, nên slug bắt đầu bằng `zen-<n>-`. `/znf:fix` chuyển dòng này sang `/znf:hotfix` khi bàn giao lỗi production. Xem [Worktree theo slug](/concepts/worktree-per-slug) và [Fix](/workflows/fix).
- **Tiêu đề PR mang mọi mã ZEN đã làm:** ship đặt mã từ tên branch lên đầu tiêu đề, rồi cộng thêm các mã trong dòng `**Việc Plane:**` (bỏ trùng), cùng một quy tắc cho ship thường và stacked PR. Xem [Ship](/workflows/ship).
- **Vòng sửa review chạy lại lint/build trước khi push:** mỗi vòng tự sửa sau review trên PR chạy lại lint và build trên chính cây đã sửa rồi mới push. Không có `--watch` thì ship dừng sau khi mở PR hoặc sau vòng review. Xem [Ship](/workflows/ship).

## v0.66.0

*2026-11-11*

- **Test chạy đúng phạm vi:** implementer trong `/znf:cook` chỉ chạy test của phần mình sửa; `/znf:ship` chạy test bị ảnh hưởng so với base và báo số test đã chạy (0 test không tính là pass); worktree hotfix vẫn chạy full suite. Full suite của PR thường để CI chạy. Xem [Ship](/workflows/ship).
- **Ship tự xử lý review trên PR:** sau khi mở PR, ship đọc dòng `PR review check:` trong `CLAUDE.md`, chờ riêng check đó (tối đa 30 phút), check đỏ thì tự sửa trong một commit mỗi vòng, chạy lại test và review cục bộ rồi mới push, tối đa 3 vòng; check xanh mới chờ CI. Project không khai báo dòng này thì ship giữ hành vi cũ. Xem [Ship](/workflows/ship).
- **Chọn mức review theo vùng nhạy cảm, không theo kích thước:** diff lớn không còn tự lên T3 (5 reviewer opus); T3 chỉ chạy khi diff đổi file code nằm trong thư mục hoặc có tên đúng bằng `auth`, `iam`, `oauth`, `security`, `permission(s)`, `tenant(s)`, `migration(s)` (thư mục như `_auth` không tính). Xem [Review và gate](/guides/review-and-gates).

## v0.65.0

*2026-11-11*

- **`plane-guard` chặn hẳn việc đặt `state`:** `workitem create/update` có `state` (khác rỗng) qua MCP `zenify-plane` bị từ chối thay vì hỏi, vì Zenie là bên chuyển state. Đổi assignee và các thao tác ghi khác vẫn hỏi như cũ; `wt new zen-<n>` không đi qua MCP nên vẫn nhận việc được. Xem [Plane cho agent](/guides/broker-client#plane-cho-agent).
- **Chế độ chỉ đọc cho Plane:** đặt env `ZENIFY_PLANE_GUARD=read` thì mọi thao tác ghi Plane qua MCP đều bị từ chối, kể cả khi input hỏng; dùng cho worker không người. Xem [Plane cho agent](/guides/broker-client#plane-cho-agent).
- **`zenify await handoff --to <tên hoặc @username>`:** điểm dừng mới để agent đề nghị giao việc cho một người; host (Zenie) đọc trường `to` và thực hiện việc giao. Xem [Bảy điểm dừng](/guides/autonomous#bảy-điểm-dừng).

## v0.64.0

*2026-11-11*

- **Skill `/znf:track`:** gõ ngắn để thao tác sổ track trong hội thoại: `add`, `drop`, `ls`, `plan`, `go`, `done`, `cancel`, `est`. Xem [`/znf:track`](/guides/track-pane#znf-track).
- **Mã ngắn cho item:** plan và backlog in mã ở đầu dòng: 4 hex cuối của id, `#<n>` cho issue/PR GitHub, `ZEN-<n>` cho việc Plane. `start --from`, `plan set`, `plan add`, `plan rm` và `backlog drop` nhận mã này thay cho id đầy đủ; mã trùng giữa nhiều item thì lệnh liệt kê ứng viên và gợi ý gõ `<repo>#<n>`. Xem [Mã ngắn](/guides/track-pane#ma-ngan).
- **`plan add` / `plan rm`:** thêm hoặc bớt việc trong plan hôm nay mà không phải đặt lại cả plan. Xem [Daily plan](/guides/track-pane#daily-plan).
- **Việc ops (kind `task`) và `end --done`:** `zenify track start --kind task` cho việc không qua ship (dọn server, chạy script…), đóng bằng `end --done`. Item `task` không làm đổi thang S/M/L hay hit rate; tab Estimate có khối `task` riêng. Xem [Việc ops](/guides/track-pane#viec-ops-kind-task).
- **Việc Plane vào backlog:** work item Plane đang giao cho bạn và còn mở hiện trong backlog với nguồn `plane`, đứng ngay sau `manual`; `start --from ZEN-<n>` bắt đầu việc từ đó. Cần PAT Plane (`zenify up --apply`); Plane lỗi chỉ hiện dòng `⚠ plane: …`, backlog GitHub vẫn có. Xem [Backlog](/guides/track-pane#backlog).
- **`zenify plane create "<title>"`:** tạo work item Plane giao cho chính bạn và in `ZEN-<n>` kèm URL; `/znf:track add --plane` gọi lệnh này. Xem [`zenify plane create`](/reference/cli/zenify_plane_create).

## v0.63.0

*2026-11-10*

- **`zenify wt new zen-<n>` xử lý Backlog như Todo:** trên Plane, Backlog và Todo giờ chỉ cho biết việc nằm ngoài hay trong cycle, không cho biết ai giữ. Việc ở Backlog hoặc Todo mà chưa ai được giao thì `wt new` chuyển sang In Progress và thêm bạn vào assignee; chỉ có bạn trong assignee thì chỉ chuyển state; có người khác trong assignee (watcher hoặc người giữ khác) thì chỉ in cảnh báo, zenie chuyển khi thấy branch được push. Xem [Worktree theo slug](/concepts/worktree-per-slug).
- **Chốt sổ track hằng ngày:** session đầu tiên của ngày tự chạy `zenify track close-day` (chỉ khi workspace đã onboard), in báo cáo ngày làm việc trước (việc xong, PR đã merge, việc dở, PR đang chờ kèm bước tiếp theo) và lưu vào `.zenify/track/days/`. Sổ `log.md` chỉ giữ 14 ngày, dòng cũ chuyển sang `.zenify/track/archive/`; việc đang mở, việc có PR merge gần đây và dòng stats cần vẫn được giữ. Lệnh cũng chạy tay được. Xem [Track pane](/guides/track-pane#chốt-sổ-hằng-ngày).
- **Tip track chỉ việc cần xử lý trước:** khi tab chưa có việc mở, tip ưu tiên PR có CI đỏ, rồi PR còn thread chưa resolve, PR bị yêu cầu sửa, PR sẵn sàng merge (nêu tên PR khi chỉ có một), rồi việc carried over đã mở từ 5 ngày hoặc bị stale. Xem [Track pane](/guides/track-pane).
- **Sổ track an toàn khi nhiều session ghi cùng lúc:** mọi lệnh ghi `log.md` đều lấy `log.lock` (chờ tối đa 2 giây), nên các tab chạy song song không ghi đè dòng của nhau.

## v0.62.0

*2026-11-10*

- **`zenify wt new zen-<n>` báo cho Plane là bạn bắt đầu làm:** slug bắt đầu bằng `zen-<n>` thì `wt new` dùng PAT Plane của bạn để chuyển việc `ZEN-<n>` sang In Progress. Việc ở Backlog, hoặc ở Todo mà chưa ai được giao, thì chuyển và thêm bạn vào assignee; Todo chỉ có bạn trong assignee thì chỉ chuyển state. Todo có người khác cùng trong assignee, việc ở Intake, Done hay Cancelled thì chỉ in cảnh báo; việc đã In Progress trở đi thì không làm gì. Plane lỗi, thiếu PAT hay quá 8 giây không phản hồi cũng chỉ in cảnh báo, worktree vẫn được tạo. Xem [Worktree theo slug](/concepts/worktree-per-slug).
- **`zenify db-read --target msghub` đọc Mongo của message-hub qua broker:** nhận mọi lệnh Mongo, không nhận `sql`/`tables`; production chỉ dành cho lead, staging mở cho dev. Xem [Đọc dữ liệu thật](/guides/read-real-data).

## v0.61.1

*2026-11-10*

- **Hết toast `timing error: no workspace` khi session rời workspace:** session mở trong workspace mà sau đó cwd chuyển sang thư mục ngoài (ví dụ knowledge store `~/.zenify/knowledge`) trước đây báo lỗi ở mỗi nhịp và mất dòng track. Giờ session vẫn ghi track vào workspace ban đầu; riêng `/clear` hay compact khi cwd đang ở ngoài thì tính là ngoài workspace. Xem [Track pane](/guides/track-pane).
- **Track pane không tự bật lại sau khi bạn đã đóng:** với `Track pane` = `auto`, pane chỉ tự mở theo prompt bạn gõ (`cook`, `fix`, `hotfix`, `ship`), không mở khi agent tự gọi skill giữa chừng (ví dụ `znf:fix` gọi tiếp `znf:ship`). Đã đóng pane thì nó không tự mở lại cho tới lần `/clear` hoặc compact kế tiếp; gõ `/track-pane` để mở lại ngay. Xem [Track pane](/guides/track-pane).
- **Track ghi lại cả khi agent tự gọi skill:** khi track đang bật, mỗi lần `cook`, `fix`, `hotfix`, `ship` hoặc `ci-watch` chạy (bạn gõ `/znf:<skill>` hay agent tự gọi giữa chừng), hook gắn luôn phần hướng dẫn tương ứng trong `skills/_shared/track.md` vào cho agent. Agent không còn bỏ qua bước ghi `zenify track`, nên số liệu track không còn trống dù PR vẫn merge đều. Xem [Track pane](/guides/track-pane).
- **`zenify obs` báo đúng lỗi khi Grafana chậm:** truy vấn qua broker hết thời gian chờ giờ báo `grafana timed out` thay vì `grafana unreachable`, để bạn phân biệt Grafana chậm với Grafana không kết nối được.

## v0.61.0

*2026-11-09*

- **`zenify wt new` với `deps: clone` bỏ được `npm ci` kể cả khi checkout chính đang ở nhánh khác:** trước đây chỉ bỏ `npm ci` khi `node_modules` ở checkout chính đã khớp lock của worktree (thường là cùng nhánh). Giờ sau mỗi lần cài thật, `wt new` tự lưu `node_modules` đó vào một cache dùng chung; lần tạo worktree sau có cùng lock sẽ copy từ cache thay vì chạy lại `npm ci`. Nhờ vậy trường hợp hay gặp trên devbox — checkout chính ở `main`, worktree base từ `staging` — không còn phải cài lại. Xem [zenify wt new](/reference/cli/zenify_wt_new) và [Chuẩn bị workspace](/guides/onboard-workspace).
- **Bật sẵn, tắt bằng `ZENIFY_DEPS_CACHE=off`:** cache mặc định bật, nằm ở `$XDG_CACHE_HOME/zenify/wt-deps` (hoặc `~/.cache/zenify/wt-deps`). Đặt `ZENIFY_DEPS_CACHE=off` để tắt, hoặc đặt bằng một đường dẫn để đổi chỗ lưu.
- **Khóa theo lock + môi trường Node:** mỗi slot cache khóa theo `package-lock.json` cộng Node ABI/platform/arch. Đổi phiên bản Node (hay OS/kiến trúc) thì tự động không trúng cache và cài lại — không cần xoá cache tay, và không bao giờ phục vụ `node_modules` build dưới ABI khác (tránh lỗi native module).
- **Chỉ lưu cây cài đầy đủ:** cache chỉ được ghi sau một lần cài thật cho ra `node_modules` khớp lock; cây cài với `ignore-scripts` (thiếu bước build native) không bao giờ được lưu. Mỗi repo giữ tối đa 5 slot, cũ nhất bị loại trước (LRU).
- **`deps: symlink` không còn đọc `ZENIFY_DEPS_CACHE`:** chế độ symlink luôn link thẳng `node_modules` của checkout chính; cache chỉ áp dụng cho `deps: clone`. Cache cũ dạng layout phẳng (do tay bạn tạo trước đây) không còn được đọc.

## v0.60.3

*2026-11-06*

- **`zenify wt new` nhanh hơn và gần như không tốn thêm disk với `deps: clone`:** khi `package-lock.json` của worktree giống checkout chính và `node_modules` ở checkout chính khớp lock, lệnh không chạy lại `npm ci` mà giữ bản copy copy-on-write. Các script `preinstall`, `postinstall`, `prepare` (ví dụ `husky`) vẫn chạy như `npm ci`. Lock khác, `node_modules` của checkout chính cũ (chưa cài lại sau khi pull), lệnh `install` tuỳ biến, hoặc repo yarn/pnpm thì vẫn cài đầy đủ như cũ; cần cài lại thì dùng `--install`. Để được lợi, chạy `npm ci` một lần ở checkout chính sau mỗi lần lock đổi. Xem [zenify wt new](/reference/cli/zenify_wt_new).

## v0.60.2

*2026-11-06*

- **Release tự cập nhật brew/scoop:** PR `chore/tap-vX.Y.Z` giờ do một GitHub App mở và tự merge khi Zenie Review xanh, nên `brew upgrade --cask zenify` và `scoop update zenify` ra bản mới mà không cần ai merge tay. Xem [Cắt release cho zenify-kit](/guides/release#cắt-release-cho-zenify-kit).
- **`zenify down` không còn để plugin mất nguồn:** marketplace `zenify-kit` chỉ bị gỡ khi đã gỡ được plugin `znf`. Xem [zenify down](/reference/cli/zenify_down).
- **Codex không liệt kê skill znf hai lần:** khi máy còn link cấp user `~/.agents/skills/znf` (chưa chạy `up --apply` bản mới), SessionStart không tạo thêm link trong workspace. Máy đã có cả hai link thì chạy `zenify up --apply` một lần. Xem [Codex](/guides/codex).
- **Plugin bị gỡ tay được cài lại:** nếu bạn đã gỡ `znf` ở workspace bằng tay, SessionStart cài lại thay vì báo lỗi mỗi lần. Plugin bạn tự tắt thì vẫn tắt, chỉ được cập nhật.
- **Ghi trust an toàn hơn:** `~/.claude.json` dạng symlink (ví dụ trong repo dotfiles) vẫn giữ là symlink; mục trust trong `~/.codex/config.toml` không còn ghi nhầm sang project khác khi file có comment chứa dấu ngoặc, và `zenify down` giữ lại mức trust bạn tự đặt.
- **`codex exec` ở gốc workspace** cần thêm `--skip-git-repo-check`, vì gốc workspace không phải git repo. Xem [Codex](/guides/codex).

## v0.60.1

*2026-11-06*

- **Release cập nhật brew/scoop qua PR:** ruleset của org chặn push thẳng lên `main`, nên sau mỗi tag GoReleaser đẩy cask Homebrew và manifest Scoop lên nhánh `chore/tap-vX.Y.Z` rồi mở PR vào `main`. `brew upgrade --cask zenify` và `scoop update zenify` chỉ ra bản mới sau khi PR đó được merge; cài qua `install.sh` thì có ngay. Xem [Cắt release cho zenify-kit](/guides/release#cắt-release-cho-zenify-kit).

## v0.60.0

*2026-11-06*

- **Kit cài theo workspace, không còn cài cấp user:** `zenify up --apply` cài plugin `znf`, hook, luật `permissions` và ba MCP server (`zenify-grafana`, `zenify-posthog`, `zenify-plane`) vào gốc workspace (`--scope local`, `<workspace>/.claude/settings.local.json`). Kit chỉ bật khi bạn mở Claude Code ở gốc workspace; mở ở thư mục con hay ngoài workspace thì không có `znf:*`, hook hay MCP của kit. Xem [Bắt đầu nhanh](/getting-started/quickstart#bước-4-kiểm-tra-skill-trong-claude-code) và [Ba lớp](/concepts/three-layers).
- **Tự dọn bản cài cũ ở `~/.claude`:** khi mọi bước cài vào workspace thành công, `zenify up` gỡ skill, hook, luật và MCP `-s user` mà kit bản cũ đã cài. Skill kit bạn đã sửa được chuyển sang `~/.zenify/backup/skills-znf-<thời điểm>` thay vì xoá; skill, hook và MCP bạn tự cấu hình giữ nguyên; luật kit bạn đã tự xoá không bị thêm lại. Một bước cài lỗi thì lệnh không gỡ gì và giữ bản cài cấp user. Xem [zenify up](/reference/cli/zenify_up).
- **Codex cũng cài theo workspace:** khi có `codex` trên PATH, hook, agent và link skill nằm trong `<workspace>/.codex` và `<workspace>/.agents`; duyệt hook mới qua `/hooks` trong Codex. Xem [Codex](/guides/codex).
- **Không phải tự thêm Plane token nữa:** chạy `zenify up --apply` trong terminal mà chưa có `PLANE_API_KEY`, lệnh mở trang tạo token của Plane, bạn chỉ cần dán token vào ô nhập ẩn. Lệnh kiểm token với Plane, in tên chủ token, lưu vào `<workspace>/.zenify/.env` rồi đăng ký `zenify-plane`. Không cần `zenify env set` như v0.58.0. Xem [Plane cho agent](/guides/broker-client#plane-cho-agent).
- **`zenify doctor` và `zenify down` theo bản cài workspace:** doctor kiểm plugin, hook và MCP trong workspace; `down` gỡ đúng những gì `up` đã ghi.
- **`/znf:ship` đếm file giao diện chính xác hơn:** lệnh mới `zenify ui-verify files` liệt kê file render trong diff, tính từ merge-base với nhánh gốc và bỏ qua file test. Lệnh này lỗi thì ship báo BLOCKED, không còn coi là "không có file giao diện". Xem [zenify ui-verify files](/reference/cli/zenify_ui-verify_files).

## v0.59.0

*2026-11-04*

- **Pane track chỉ báo chờ khi bạn thật sự phải làm gì:** `🔥 Rolling boil` chỉ còn tab đang hỏi bạn (`AskUserQuestion`) hoặc đang hiện hộp xin quyền; lời xin quyền mà classifier của Auto mode tự duyệt không còn hiện ở đó và không tính là thời gian chờ. Tab còn subagent đang chạy (kể cả chạy nền sau khi lượt chính xong) vẫn nằm trong `🥘 Cooking` tới khi subagent cuối cùng dừng. Xem [Pane track](/guides/track-pane#năm-tab).
- **`🍳 Cooked` tách việc còn PR chưa merge:** ✅ chỉ hiện khi việc đã xong và mọi PR của nó đã merge; xong mà còn PR chưa merge thì hiện ⏳.
- **Đổi tab của pane track bằng phím:** trên màn hình thường (không fullscreen), terminal không báo click về cho pane nên trước đây không bấm được tab. Giờ bấm `ctrl+x tab` để pane nhận bàn phím, rồi `1`–`5` (Kitchen, Today, Estimate, Quality, Backlog); `Esc` quay lại prompt. Pane chưa nhận bàn phím thì dưới hàng tab có dòng mờ nhắc cách bấm. Fullscreen vẫn click được như cũ. Xem [Pane track](/guides/track-pane#năm-tab).
- **`/znf:ci-watch` không còn báo xanh nhầm:** vòng chờ CI gọi `command grep`, nên wrapper `grep` (ugrep) của harness không làm run đang chạy hoặc run đỏ bị đọc thành xanh nữa. Xem [ci-watch](/reference/skills/ci-watch).

## v0.58.0

*2026-11-04*

- **Plane MCP `zenify-plane` cho Claude Code:** agent đọc và ghi Plane bằng PAT của chính bạn, không qua token của Zenie.
  - Lệnh đọc (work item, cycle, module, Intake) chạy thẳng; mọi lệnh ghi luôn hỏi bạn trước, kể cả khi bật bypass (hook `plane-guard`).
  - Cách bật: `brew install uv`, tạo PAT trên Plane, `zenify env set PLANE_API_KEY`, rồi `zenify up --apply` và mở lại Claude Code.
  - Chưa có PAT hoặc chưa có `uv` thì `zenify up` bỏ qua bước này, không báo lỗi. Profile riêng (`CLAUDE_CONFIG_DIR` khác mặc định) không được đăng ký.

  Xem [Plane cho agent](/guides/broker-client#plane-cho-agent).
- **Hook `tmp-check` cảnh báo khi thư mục tạm bị ngập:** đầu phiên, nếu thư mục tạm của user hoặc `/tmp` có từ 50.000 mục trở lên (hoặc đọc không xong trong 3 giây), Claude Code hiện khối `<tmp-check>`. Thư mục tạm quá đầy có thể làm macOS treo khi khởi động. Xem [Quan sát và an toàn](/guides/observe-and-safety).

## v0.57.0

*2026-11-03*

- **`/znf:hotfix` tự chạy được, và `/znf:fix` tự chuyển sang khi lỗi ở production:** không cần gõ `/hotfix` cố định nữa.
  - Sau bước 2 (đã xác nhận nguyên nhân), nếu có bằng chứng production (PostHog, Loki, trace Tempo, `zenify obs --prd`, hoặc báo cáo khách hàng trên tenant prd), `/znf:fix` gọi `/znf:hotfix`. Hotfix nhận lại nguyên nhân đã xác nhận và `track id`, không chẩn đoán lại.
  - Hotfix chỉ hỏi bạn ở bốn chỗ: base hotfix không xác nhận được bằng tag release (kể cả khi base hotfix trùng `baseRef` của repo); lỗi có thể đến từ lần deploy gần nhất hoặc không chứng minh được là lỗi cũ hơn; diff quá 3 file hoặc đụng tài nguyên dùng chung (đếm lại sau mỗi vòng sửa của `/znf:ship`); và merge.
  - Lỗi có từ trước tag release liền trước (xác định bằng `git blame` trên đúng dòng lỗi) thì hotfix tự sửa xuôi và ghi lý do.
  - Sau merge: đồng bộ base hotfix sang `baseRef` của repo; kiểm tra sau deploy chạy khi production đã có bản sửa (tag hoặc kiểm build).
  - Bỏ công thức hotfix tay (`zenify hotfix baseref` + `wt new --type hotfix`) khỏi discipline: `/znf:hotfix` là đường duy nhất.

  Xem [hotfix](/workflows/hotfix) và [fix](/workflows/fix).
- **Release chỉ giữ 10 bản mới nhất:** sau mỗi lần release thành công, GitHub Release và tag cũ hơn 10 bản gần nhất được tự dọn.

## v0.56.0

*2026-11-03*

- **Pane track có tab Kitchen, đồng bộ giữa các tab:** tab đầu đổi thành `Kitchen`, giống nhau ở mọi tab Claude Code trong workspace và cập nhật trong khoảng 2 giây qua file `pulse`. Từ trên xuống, Kitchen có:
  - `📌 Carried over`: việc còn dở từ các ngày trước, kèm tóm tắt ngày làm việc gần nhất (bỏ qua cuối tuần).
  - `🥘 Cooking`: các tab đang làm ngay lúc này, có spinner.
  - `🔥 Rolling boil`: các tab đang hỏi bạn hoặc chờ bạn cấp quyền, kèm tên tab Claude Code và session.
  - `🍳 Cooked`: việc xong hôm nay, mỗi PR là một link `repo#n` bấm được.

  Xem [Pane track](/guides/track-pane).
- **Số liệu tính theo thời gian thật:**
  - Estimate và status line so với thời gian wall (`<wall>m/<est> (agent Nm)`).
  - Thang S/M/L mặc định là 15/45/120 phút cho tới khi có 20 việc thật, sau đó học từ chính các việc đó. History onboard không còn được tính vào số liệu.
  - Số nào có dưới 5 mẫu thì ẩn và ghi `need 5 samples (have N)`.
  - Bỏ dòng token.
  - Pane và status line chuyển sang tiếng Anh. Tab `Tổng` đổi thành `Today`.
- **Khóa việc trong Backlog:**
  - `zenify track start --from` từ chối mục đã có tab khác nhận (`track: <x> is taken by <id>`).
  - `--from` nhận thêm id SDD (`repos/<repo>/.znf/sdd/<plan>/progress.md:<dòng>`).
  - Backlog sắp theo est rồi theo tuổi, gộp trùng giữa mục thêm tay và issue GitHub, và mục có URL là link bấm được.
  - Skill giờ chạy `track start` trước khi điều tra. Hotfix kết thúc bằng `--pr`.
- **`wt new` đẩy branch lên `origin`:** việc hiện là đã bắt đầu ngay khi tạo worktree (trừ hotfix và repo không có `origin`). `wt rm` và `wt sweep` xóa branch remote đó, nhưng chỉ khi chưa ai commit lên nó. Xem [Worktree theo slug](/concepts/worktree-per-slug).
- **Broker khóa `mcp-grafana` bằng token theo tiến trình:** một tiến trình trong cùng container không còn gọi thẳng `mcp-grafana` để đi vòng audit log. Không cần cấu hình thêm. Xem [Dựng host credential broker](/guides/broker-host).
- **Playwright báo rõ thư mục chromium còn thiếu,** cả trước khi tải lẫn trong lỗi cài đặt.
- **Binary và plugin phải cài cùng nhau (thay đổi phá vỡ):** binary cũ không đọc được dữ liệu track mà bản này ghi:
  - Dòng `end` có bốn trường bị tính là lỗi.
  - State `idle` bị đếm là dòng malformed.
  - Lượt chạy bắt đầu bằng `--from <id sdd>` bị bỏ qua hoàn toàn, và mục SDD đó hiện lại trong Backlog.
  - Khóa "mỗi mục chỉ lấy một lần" chỉ đúng khi mọi tab chạy binary mới.

  Cập nhật bằng `brew upgrade --cask zenify && zenify up --apply` (hoặc `zenify update`).

## v0.55.0

*2026-11-02*

- **Pane track thay pane nonstop:** feature mới `track` (`zenify feature track on`) ghi sổ chung cho cả workspace ở `.zenify/track/`. `cook`, `fix`, `hotfix`, `ship` và `ci-watch` tự ghi bắt đầu, ước lượng S/M/L, vòng fix, kết quả ship, CI và PR qua [`zenify track`](/reference/cli/zenify_track); khi `track` bật, `/znf:ship` luôn chạy `ci-watch` sau khi mở PR (như `--watch`) để ghi kết quả CI. Pane mở khi chạy `/znf:cook`, `/znf:fix`, `/znf:hotfix`, `/znf:ship` (hoặc lệnh `/track-pane`), có năm tab: `Tab này`, `Tổng`, `Estimate`, `Chất lượng`, `Backlog`. Hook đo thời gian agent, thời gian chờ (hỏi người, chờ quyền, rảnh), giai đoạn và token theo model cho việc đang mở. Xem [Pane track](/guides/track-pane).
- **Status line luôn hiện trong workspace:** dòng `track` cho biết việc đang mở, giai đoạn, phút agent so với est, số việc hôm nay, PR và tỉ lệ đoán đúng est. Status line kèm tối đa một tip theo ngữ cảnh: nhắc onboard, còn việc trong backlog, chưa có est, vượt est, PR chờ merge.
- **Backlog và onboard:** [`zenify track backlog`](/reference/cli/zenify_track_backlog) gộp việc thêm tay, issue GitHub đang mở của bạn, dòng `minor (deferred)` / `parked` trong ledger SDD và việc bị bỏ dở. Bắt đầu từ backlog bằng `zenify track start --from <bid|issue url>`. `zenify track onboard history` dựng thang S/M/L từ lịch sử transcript (không lưu nội dung chat); lần đầu, gõ "hey claude onboard track" để agent làm cả bước này.
- **Setting của kit trong `/config`:** plugin `znf` có các dòng Dev track, GitHub issues, Track pane, Status line tips và Reviewer trong `/config` của Claude Code. Các dòng này chỉ hiện trong workspace zenify. Đổi một dòng thì chạy đúng lệnh `zenify` tương ứng. Lệnh mới [`zenify reviewer set`](/reference/cli/zenify_reviewer_set) và [`zenify reviewer get`](/reference/cli/zenify_reviewer_get).
- **Gỡ nonstop (thay đổi phá vỡ):** skill `/znf:nonstop`, lệnh `zenify nonstop stats` và trang hướng dẫn pane nonstop đã bị gỡ; dùng pane track thay thế. Binary và plugin của bản này phải cài cùng nhau: plugin mới gọi `zenify track` và `zenify reviewer get`.
- **Self-hosted await:** `zenify await` kết thúc lượt (thoát 0, in `await recorded: end your turn now and do nothing else`) thay vì thoát mã 8 khi có `ZNF_AWAIT=end-turn` cùng `ZNF_AUTONOMOUS=1`, dùng cho worker chạy trong session self-hosted. Xem [Chế độ không người](/guides/autonomous).

## v0.54.0

*2026-10-31*

- **Worker hỏi người có cấu trúc:** lệnh `zenify await` có thêm kind `question`, kèm `--questions <file.json>`: mảng 1 đến 5 câu `{text, options, audience}`, mỗi câu tối đa 4 lựa chọn (không có lựa chọn là trả lời tự do), `audience` là `business` hoặc `technical`. Lệnh vẫn thoát mã 8; kind khác mà truyền `--questions`, hoặc `question` thiếu file hay sai dạng, thì thoát mã 2. Xem [`zenify await`](/reference/cli/zenify_await) và [Hỏi người](/guides/autonomous#questions).
- **Chế độ không người chỉ hỏi khi đáng hỏi:** agent chỉ hỏi khi đáp án đổi hành vi, tiêu chí nghiệm thu, phạm vi hoặc dẫn tới việc khó hoàn tác; còn lại tự quyết và ghi `Ruling`. Tối đa 2 lượt hỏi trước spec (clarify-lite chỉ tính là một lượt khi nó thật sự hỏi, không thì là `Ruling`), vẫn chưa rõ thì `needs-human`. Agent ghi `.zenify/dialogue.md` trước mỗi câu hỏi để resume không hỏi lại; câu hỏi `business` viết bằng ngôn ngữ nghiệp vụ. Câu hỏi giữa lúc làm: commit phần dở và ghi ledger rồi mới await; nếu spec đổi thì gửi lại `zenify await spec` với summary `Spec changed`. Xem [Chế độ không người](/guides/autonomous).
- **Cổng duyệt plan có điều kiện:** bước 5b của `cook` ở chế độ không người chỉ chờ người duyệt plan khi plan đụng từ 2 repo trở lên, đụng chính `.github/risk-paths.json`, đụng file khớp `.github/risk-paths.json` (đọc từ base ref, không đọc bản trong worktree), hoặc `znf:analyze` báo CRITICAL/HIGH; trường hợp khác agent ghi `Ruling` và chạy tiếp.
- **`zenify ensure` tạo marker workspace:** `zenify ensure --workspace <dir>` tạo `<dir>/.zenify/manifest.json` khi chưa có, không ghi đè file đã có và không tạo marker lồng bên trong một workspace khác (chạy không có `--workspace` từ một repo thì nhắm workspace chứa repo đó), nên container worker không có `zenify up` vẫn được `zenify wt` nhận là workspace. Xem [`zenify ensure`](/reference/cli/zenify_ensure).
- **Research kiểm tra first-party trước:** `/znf:research` có Bước 0 bắt buộc — trước khi tách câu hỏi con, một worker fetch docs index (`llms.txt` / sitemap) và changelog 6 tháng của mỗi tool thiết kế dựa vào (Claude Code, GitHub…), tìm theo từ khoá năng lực, và báo cáo mở đầu bằng mục **First-party** (không thấy thì ghi từ khoá đã tìm). Kết quả first-party được verify ngay; chỉ phần vendor đã phủ có claim đã verify mới bị loại khỏi phạm vi research, trang sót vì hết cap có worker bù đọc riêng. Xem [Research có kiểm chứng](/concepts/research#bước-0-kiểm-tra-first-party).
- **Brainstorming:** checklist research thêm mục "thiết kế dựng hạ tầng quanh tool bên thứ ba", luôn đúng với loại thiết kế đó. Trường Approach của spec có thêm dòng `First-party:`; `/znf:analyze` gắn MEDIUM khi thiếu.

## v0.53.1

*2026-10-29*

- **Pane nonstop gọn hơn:** tab Need Human bỏ dòng tiêu đề `CẦN ANH` lặp lại tên tab; câu hỏi chờ bạn hiện ngay dưới hàng tab, mục `CHỜ MERGE` giữ nguyên.
- **Chat nonstop yên hơn:** khi chạy tương tác (có pane), worker báo xong thì orchestrator chỉ cập nhật ledger và pane, không in lại khối tiến độ. Chat chỉ có một dòng khi cần bạn: câu hỏi mới, PR sẵn sàng merge kèm lệnh, hoặc lỗi cần quyết. Lúc bạn đang trao đổi về một task, báo cáo của worker khác chờ tới khi xong mới hiện. Hỏi trạng thái, hoặc chạy headless, thì vẫn có khối tiến độ đầy đủ.

## v0.53.0

*2026-10-29*

- **Pane nonstop cạnh chat:** gõ `/znf:nonstop` (hoặc `/nonstop-pane`) mở một pane `Nonstop` bên phải chat, tự cập nhật, không tốn lượt chat. Hàng tab `Need Human │ In Progress │ Pending │ Done` (tab đang chọn tô màu), khu `Thống kê` cố định ở đáy và dòng `Xem thêm thông tin` mở trang định nghĩa chỉ số trong knowledge view của workspace. Task và câu hỏi có priority `P0`–`P3`, bấm id để mở rộng, PR và issue là link. Session thường không tự mở pane. Pane chỉ dock cạnh chat khi Claude Code chạy fullscreen. Xem Pane nonstop (đã gỡ).
- **Theo dõi PR và merge từ pane:** khu `ĐANG WATCH` hiện CI, `Zenie Review` và số review thread mở của mọi PR còn mở. PR chỉ vào `CHỜ MERGE` khi CLEAN hoặc UNSTABLE, Zenie pass và 0 thread mở. Nút `[merge]` cần bấm hai lần trong 5 giây; ngay trước khi merge pane đọc lại PR và chạy `gh pr merge --merge --match-head-commit <sha>`, nên head hay base đổi thì không merge. `[c]` copy lệnh merge.
- **Status line nonstop:** `nonstop ▶ · In Progress: 1/2 · Need Human: 5 · Pending: 2 · Done: 5/8 · Ready: 2 · CI ✗: 1 · Threads: 3 · 11 pts · hit 71%`; mục bằng 0 thì ẩn.
- **Lệnh mới `zenify nonstop stats`:** nguồn duy nhất cho thang size và thống kê của nonstop (`--json` cho pane và orchestrator, `--dir` chọn thư mục ledger). Thang S/M/L tự học từ thời gian làm thật (phân vị 25/50/90 của 60 task gần nhất, cần ít nhất 20 task; trước đó dùng 5/20/60 phút), kèm hit rate, điểm/ngày, tỉ lệ thời gian review, tier T1/T2/T3 và gợi ý calibration theo repo và loại task. Xem `zenify nonstop stats` (đã gỡ).
- **Tự đo thời gian:** pane ghi `durations.log` cạnh ledger cho mỗi lượt worker và reviewer chạy xong, tách `work` với `review`; thời gian chờ người không bị tính. Dòng `estimates.md` lên v2 13 trường (thêm `work`, `review`, `path` của brainstorming, `tier` của review); dòng v1 vẫn đọc được.
- **Skill nonstop:** ledger chỉ ghi dòng 10 trường có `priority` (không bảng, không `###`), re-entry gặp section dạng bảng thì viết lại trước khi dispatch; orchestrator không còn ghi thời gian bằng tay mà lấy thang và thống kê từ `zenify nonstop stats --json --dir <ledger>`.

## v0.52.0

*2026-10-29*

- **Mã ticket trong tiêu đề PR:** branch có `zen-<n>` ở ranh giới slug (ví dụ `<user>/fix/zen-123-session-timeout`) thì `/znf:ship` đặt `ZEN-<n>` ngay sau dấu hai chấm của tiêu đề: `fix(session): ZEN-123 <mô tả>`. Branch không có mã thì tiêu đề giữ nguyên. Với stacked PR, thân PR của mọi lớp trừ lớp trên cùng có dòng `Part of ZEN-<n>`. Xem [Mã ticket trong tiêu đề PR](/workflows/ship#mã-ticket-trong-tiêu-đề-pr).
- **Slug mang mã ticket:** `zenify wt new zen-123-session-timeout --type fix` tạo branch `<user>/fix/zen-123-session-timeout`, đúng chỗ ship đọc mã. Xem [Worktree theo slug](/concepts/worktree-per-slug).
- **`zenify release-report` chạy theo tag:** team đã bỏ nhánh `release<N>`, nên lệnh giờ nhận tag `vYYMMDD.n` (`zenify release-report v261104.0`) và ghi `<tag>.md`. Mỗi repo được tính từ tag liền trước tới tag đó, kể cả tag hotfix, nên tuần có hotfix ra nhiều báo cáo. Không truyền tag thì lệnh lấy tag mới nhất trong cả workspace và chỉ báo cáo các repo mang tag đó. Repo được ghim trong `.zenify/release-repos.txt` mà chưa có tag nào có dòng "chưa có tag"; ở chế độ tự dò, repo không có tag bị bỏ khỏi báo cáo. Bỏ ngày cắt nhánh và dòng "Không ship" khỏi báo cáo. Xem [Release và báo cáo](/guides/release).

## v0.51.1

*2026-10-29*

- **Base hotfix lấy từ một chỗ duy nhất:** `zenify wt new --type hotfix` và `zenify hotfix baseref` giờ luôn ra cùng một ref. Có `hotfixBaseRef` trong `.claude/worktree.json` thì dùng nó, không có thì dùng `baseRef` của repo kèm một dòng cảnh báo. Trước đây hai lệnh có thể ra hai nhánh khác nhau. Xem [Base ref, hotfix base, port block](/concepts/base-ref-and-ports).
- **Bỏ chiến lược `release-latest`:** chiến lược này đoán nhánh `release<N>` lớn nhất, nên khi team thôi cắt nhánh release thì hotfix có thể tách từ một bản đã cũ nhiều tuần. Giờ lệnh báo lỗi và hướng dẫn khai `"hotfix": {"baseStrategy": "custom"}` cùng `"hotfixBaseRef"`, ví dụ `origin/main`. Các repo zenify đã khai sẵn `origin/main`.

## v0.51.0

*2026-10-27*

- Lệnh mới `zenify ensure --workspace <dir>`: ghi hook, model phiên chính và `CLAUDE_CODE_SUBAGENT_MODEL` giống `zenify up`, dùng cho máy không chạy `zenify up`, ví dụ worker zenie trong container. Worker nhờ đó chạy cùng cấu hình với máy local trên cùng bản kit.

## v0.50.0

*2026-10-27*

- **`zenify feature` bật/tắt tính năng tuỳ chọn:** `zenify feature github.issues on|off` ghi khoá `features:` trong `.zenify-overlay.yaml`, `zenify feature` không đối số liệt kê trạng thái. Đầu phiên có dòng `features: …` khi có tính năng đang bật. Khi `github.issues` bật, ship gắn một issue GitHub trước khi mở PR (dùng issue có sẵn trong phiên, spec hay ledger, kiểm trùng trước khi tạo mới). Xem [Gắn issue GitHub](/workflows/ship#gắn-issue-github-tuỳ-chọn).
- **`ci-watch` chờ PR sẵn sàng merge:** CI xanh chưa đủ, skill chờ PR ở trạng thái CLEAN rồi in URL PR kèm lệnh `! gh pr merge …` cho bạn tự chạy; bị chặn thì liệt kê review thread chưa xử lý. Skill không tự merge. Xem [Sau khi mở PR: `--watch`](/workflows/ship#sau-khi-mở-pr-watch).
- **Skill mới `znf:nonstop`:** chạy cả ngày làm việc từ một lệnh: lập plan đầu ngày chờ bạn duyệt, giao việc liên tục cho các worker, review từng việc trước khi mở PR, tổng kết cuối ngày kèm việc chuyển sang hôm sau. Chỉ lấy issue và PR của chính bạn hoặc được giao cho bạn; không bao giờ merge. Xem [Chọn workflow](/workflows/).
- **Review không bỏ sót file mới chưa commit:** khi review một cây chưa commit, file mới chưa track được đếm dòng và đưa vào bundle (file nhị phân tính 0 dòng, tên file Unicode giữ nguyên), nên diff lớn không còn lọt file mới khỏi review.
- **QA tách tiêu chí nhiều điều kiện:** một dòng tiêu chí dạng "khi A thì X; khi B thì Y" được `znf:qa` viết thành một cặp `Bước:`/`Thấy:` cho mỗi điều kiện, và journey có một test cho mỗi cặp, nên bản sửa chỉ xử lý một điều kiện sẽ bị đỏ. Xem [Journey E2E](/workflows/ui-testing#journey-e2e).

## v0.49.0

*2026-10-26*

- **`zenify e2e login` và `zenify e2e run --local` đọc tài khoản theo vai từ file:** khi `ZNF_E2E_ACCOUNTS_FILE` trỏ tới file JSON dạng `{"<vai>": {"domain", "email", "password"}}`, lệnh lấy tài khoản của `--role` từ file đó, không gọi broker và không cần manifest khai `broker:`. Không có `--role` thì dùng vai `administrator`. Vai không có trong file, file không đọc được, JSON hỏng hay trường rỗng đều thoát mã 2, thông báo không bao giờ in giá trị. `e2e run` chạy Docker và `visual check` không đọc biến này. Dùng cho sandbox của worker, nơi tài khoản broker trên staging không đăng nhập được. Xem [Journey E2E](/workflows/ui-testing#journey-e2e).
- **Trang hướng dẫn Zenie review trên PR:** giải thích khi nào Zenie review, cách chấm điểm, check `Zenie Review` xanh hay đỏ khi nào, và các lệnh `@zenieai` gõ được trên PR. Xem [Zenie review trên PR](/guides/zenie-review).

## v0.48.0

*2026-10-25*

- **`zenify e2e run --local` chạy journey không cần Docker:** journey chạy trên Playwright của máy, dùng chung harness với `zenify e2e login`, chỉ nhận app loopback (`--port` hoặc `--base-url` localhost). Lệnh giữ khóa `harness.lock` suốt lần chạy, nên hai lần `--local` trên cùng máy đi lần lượt. Đã có đúng revision `chromium` và `chromium-headless-shell` (cài trọn vẹn) thì không cần mạng. `--prepare` chỉ chuẩn bị harness rồi thoát. Xem [Journey E2E](/workflows/ui-testing#journey-e2e).
- **Journey gắn kịch bản nghiệm thu đã chốt:** journey có dòng `// @scenario ZEN-<n>` được lint với `.znf/e2e/scenarios/ZEN-<n>.md`. Mỗi test mang `@ac:<n>` trong tiêu đề, mọi `@ac` loại `e2e` phải có test, mọi chuỗi trong câu lệnh `expect` phải có nguyên văn trong kịch bản, và mọi kiểu skip (`test.skip`, `test.step.skip`, `.skip()` của `testInfo`…) bị chặn. Journey không có dòng `@scenario` giữ luật cũ. Xem [Journey E2E](/workflows/ui-testing#journey-e2e).
- **Skill `/znf:qa` cho run QA của worker:** viết kịch bản nghiệm thu đóng băng trước khi có code dev, journey phải đỏ ở một `expect` trên code gốc, và chế độ `bind` gắn journey vào code đã xong mà không sửa expect. Xem [/znf:qa](/reference/skills/qa).
- **Chế độ không người chạy ui-verifier khi sandbox có web app:** khi biến `ZNF_SANDBOX_WEB_PORT` được đặt, agent đăng nhập bằng `zenify e2e login --port $ZNF_SANDBOX_WEB_PORT --role <vai>`, dispatch ui-verifier như chế độ người, và chạy journey bằng `zenify e2e run --local`. Không có biến đó thì hành vi cũ giữ nguyên. Xem [Diff đụng UI](/guides/autonomous#ui).
- **Resume một câu hỏi bằng `answered:`:** worker nhận thêm prompt `resume <id> answered: <câu trả lời>` cho bản ghi `needs-human` là câu hỏi, bên cạnh `approved` và `rejected: <lý do>`. Xem [Resume](/guides/autonomous#resume).

## v0.47.0

*2026-10-25*

- **`znf:ui-verifier` điều khiển trình duyệt qua `zenify browser` thay cho Playwright MCP:** lệnh mới `zenify browser -s=<phiên> <lệnh>` chạy `@playwright/cli` 0.1.22 đã ghim. Mỗi phiên có thư mục riêng dưới `~/.zenify/playwright/sessions/<phiên>/` và in đường dẫn tuyệt đối cho mọi file nó ghi, nên nhiều verifier chạy song song được mà không lẫn trang của nhau. Lệnh chỉ nhận các lệnh con verifier cần (`open`, `goto`, `snapshot`, `find`, `click`, `fill`, `eval`, `screenshot`, `console`, `resize`, `state-load`, `close`…), và từ chối `run-code`, `upload`, `close-all`, cờ `--config`/`--profile`/`--persistent` cùng `--filename` có đường dẫn. Xem [Kiểm UI](/workflows/ui-testing) và [`zenify browser`](/reference/cli/zenify_browser).
- **`zenify up` cài playwright-cli và gỡ Playwright MCP của kit:** workspace có repo frontend được cài CLI cùng chromium 1247. Đăng ký MCP `playwright` do kit tạo bị gỡ khỏi Claude và Codex, cùng các quyền `mcp__playwright__*`; đăng ký bạn tự cấu hình được giữ nguyên. `zenify doctor` giờ kiểm CLI và chromium thay cho MCP. Sau khi nâng cấp phải chạy `zenify up --apply` một lần, nếu không ui-verifier báo BLOCKED vì thiếu playwright-cli.

## v0.46.0

*2026-10-24*

- **`zenify e2e run --base-url <origin>` chạy journey trên staging:** thay `--port` bằng `--base-url` để journey chạy trên một origin có sẵn thay cho dev server local, ví dụ `https://staging.example.com`. Origin phải nằm trong `baseUrls` của `.znf/e2e/e2e.config.json` (so khớp scheme, host và port; path bị bỏ qua), nếu không lệnh thoát mã 2 trước khi chạy Docker. Container nhận đúng origin đã qua kiểm tra, không nhận path hay query. `--base-url` loại trừ `--port`: phải đưa đúng một trong hai. Xem [Journey E2E](/workflows/ui-testing#journey-e2e).
- **Broker nhận OIDC token của GitHub Actions trên `/token`:** workflow E2E không có token người dùng có thể gửi `{"oidc_token":"..."}` tới `POST /token` để nhận role `e2e`. Broker chỉ cấp role này cho workflow có `workflow_ref` nằm trong khoá `e2e_workflows` của config broker (mặc định rỗng: không nhận OIDC). Role `e2e` chỉ gọi được `POST /e2e/account`, mọi route khác trả 403. Deploy image broker mới trước rồi mới thêm `e2e_workflows`, vì image cũ không khởi động khi gặp khoá lạ. Xem [Role `e2e` cho GitHub Actions](/guides/broker-host#role-e2e).
- **Skill `/znf:top-issues` khảo sát Grafana và xếp top 5 issue hệ thống:** gõ `/znf:top-issues` (mặc định prd, thêm `--stg` cho staging, `--since <duration>` đổi cửa sổ tối đa 48h, liệt kê service id để thu hẹp) để skill đọc alert, lỗi theo route, p95, log lỗi và backlog queue, chấm điểm theo đối tượng, tenant, money path và xu hướng, rồi đề xuất cách xử lý cho từng issue. Skill chỉ đọc; issue bạn chọn được chuyển sang `/znf:fix`. Báo cáo ghi vào `docs/exports/_cross/`. Xem [/znf:top-issues](/reference/skills/top-issues).
- **brokerclient tự dùng OIDC trong GitHub Actions:** khi chạy trong Actions và job được cấp `permissions: id-token: write`, các lệnh gọi broker (như `zenify e2e run`) tự xin OIDC token và đổi lấy token role `e2e`, không cần đăng nhập GitHub. Ngoài Actions hoặc thiếu `id-token: write` thì luồng đăng nhập cũ giữ nguyên.

## v0.45.1

*2026-10-23*

- **Skill `znf:ci-watch` theo dõi CI của commit vừa push:** sau khi push, gõ `/znf:ci-watch` để Claude theo dõi GitHub Actions của commit `HEAD` ở chế độ nền và đánh thức phiên khi CI chạy xong. Skill chỉ báo xanh khi danh sách run đứng yên ít nhất 60 giây. Có run lỗi thì skill tự giao URL run cho `/znf:fix`, rồi theo dõi commit mới; vòng 2 vẫn đỏ thì dừng và báo. Xem [/znf:ci-watch](/reference/skills/ci-watch).
  - `/znf:ship --watch` tự gọi `znf:ci-watch` sau khi mở PR.

## v0.45.0

*2026-10-22*

- **Worker tự động kiểm UI bằng `needs-human`:** khi `ZNF_AUTONOMOUS=1`, `zenify ui-verify check` mà chưa có bằng chứng UI-verify khớp HEAD thì ghi một bản ghi chờ duyệt `needs-human` (summary bắt đầu bằng `cần kiểm UI:`), in `id` rồi thoát mã 8, thay vì mã 1 (BLOCKED). Bước 4 của `/ship` cũng dừng bằng `zenify await needs-human` thay vì dispatch ui-verifier khi diff có file hiển thị UI. Ngoài chế độ tự động, lệnh giữ nguyên hành vi cũ. Xem [Chế độ tự động](/guides/autonomous#ui).
- **`wt` seed deps từ `ZENIFY_DEPS_CACHE`:** khi biến này được đặt và có `<repo>/<thư mục deps>` trong cache, `zenify wt new` (chế độ `symlink` hoặc `clone`) lấy deps từ cache nếu `package-lock.json` của cache khớp từng byte với worktree. Lock khác hoặc không đọc được thì bỏ cache và chạy lệnh install như trước. Không đặt biến thì hành vi không đổi.
- **Skill `run` có quy tắc khởi động cho sandbox của worker:** khi `ZNF_AUTONOMOUS=1`, skill trỏ tới `references/autonomous-sandbox.md`: chỉ khởi động app mà thay đổi cần, chạy `worker-env.mjs` trước, be chạy Node 16, đọc port từ `deploy/worker/AGENTS.md`. Sandbox không có FE nên không có URL cho `znf:ui-verifier`; kiểm bằng request thật và trích output.

## v0.44.0

*2026-10-22*

- **Chế độ tự động cho worker không người trông (`ZNF_AUTONOMOUS=1`):** khi biến này bật, dòng đầu session nhắc agent đọc `_shared/autonomous.md`. Ở các cổng duyệt, agent tự quyết và ghi lại thành một dòng `Ruling`. Riêng spec, plan, ghi dữ liệu production, merge, xoá không khôi phục được, revert hay tắt production và credential thì agent dừng lại chờ người. Xem [Chế độ tự động](/guides/autonomous).
  - Lệnh mới `zenify await <spec|plan|data-write|irreversible|needs-human>` ghi một bản ghi chờ duyệt vào `~/.zenify/await/` rồi thoát mã 8; `zenify await show <id>` in lại bản ghi đó.
- **Role `agent` trên broker:** token cài đặt GitHub App (`ghs_`) của bot có trong `agent_ids` nhận role `agent`. Role này đọc được staging và production, ghi được staging. Nó không nhận credential ghi production, cũng không nhận credential lumi-agent trên production. Danh tính agent lấy từ `GH_TOKEN`. Nếu `ZNF_TASK_ID` được đặt, mỗi dòng audit của broker ghi kèm mã task đó. Xem [Broker cho người dùng](/guides/broker-client) và [Broker host](/guides/broker-host).
  - `zenify data run --prd --write` chạy dưới role `agent` thì dừng lại và in sẵn lệnh `zenify await data-write`, kèm chuỗi lệnh để lead chạy trên máy mình.
- **`zenify pm`:** chạy đúng trình quản lý package của repo (pnpm, yarn, npm hoặc bun), chọn theo trường `packageManager` hoặc theo lockfile. Không xác định được thì lệnh từ chối, không đoán. `zenify up` cài thêm shim `wt` và `pm` vào `~/.local/bin`. Xem [zenify pm](/reference/cli/zenify_pm).
- **`zenify wt base`:** in base ref của worktree hiện tại (`wt.base`, nếu không có thì `baseRef`, cuối cùng là `origin/main`). Bước review của `/ship` và SDD giờ tính merge-base từ base ref này. Xem [zenify wt base](/reference/cli/zenify_wt_base).

## v0.43.0

*2026-10-21*

- **NPM_TOKEN cho package private trên GitHub Packages:** khi một repo trong workspace cài package từ `npm.pkg.github.com` (`.npmrc` đọc token từ `${NPM_TOKEN}`), `zenify up` thêm dòng `export NPM_TOKEN="${NPM_TOKEN:-$(gh auth token 2>/dev/null)}" # zenify-npm-token` vào profile shell và xin thêm scope `read:packages` cho `gh` khi cần. `NPM_TOKEN` bạn đã tự đặt thì được giữ nguyên. Xem [Onboard workspace](/guides/onboard-workspace).
  - Lệnh mới `zenify npm login` làm riêng bước này, kể cả khi không có repo nào cần hoặc khi đứng ngoài workspace. Xem [zenify npm login](/reference/cli/zenify_npm_login).
  - `zenify doctor` có mục `npm token (GitHub Packages)`, và `zenify doctor --fix` tự sửa mục này. Trong terminal, bước sửa có thể mở trình duyệt để cấp scope `read:packages`.
  - Mục này chỉ xét account github.com đang active, và báo `gh auth status timed out` nếu `gh` không trả lời sau 10 giây.
  - Lưu ý: `NPM_TOKEN` là toàn bộ token của `gh auth token`, không chỉ scope `read:packages`. Gỡ bằng cách xoá dòng có `# zenify-npm-token`.
- **`zenify db-read --target lumi`:** đọc MySQL của lumi-agent qua broker, chỉ `sql` và `tables`; trên production chỉ dành cho lead. Xem [Broker cho người dùng](/guides/broker-client). Người vận hành broker cần thêm tunnel staging, xem [Broker host](/guides/broker-host).

## v0.42.0

*2026-10-18*

- **Tóm tắt route và trace:** lệnh mới `zenify obs <id> --route "<METHOD path>" --prd|--stg` cho biết route chậm hay lỗi (tốc độ, p50/p95/p99, tỉ lệ lỗi, trace mẫu), và `zenify obs --trace <trace-id> --prd|--stg` tóm tắt một trace cùng log liên quan. Broker che PII theo mẫu (tên và địa chỉ viết tự do không được che) và cắt output ở 32 KB. Xem [zenify obs](/reference/cli/zenify_obs) và [Quan sát và an toàn](/guides/observe-and-safety#zenify-obs).
  - Agent điều tra lỗi hoặc chậm chạy `zenify obs` trước, chỉ dùng tool Grafana trực tiếp khi cần chi tiết. Mã thoát 5 nghĩa là broker chưa bật `obs`.
  - Công thức "trace sang log" trong tài liệu agent sửa lại: tra app Loki của từng service từ `zenify catalog` thay vì selector khớp mọi giá trị mà Loki từ chối.
- **Broker:** route mới `POST /obs/route` và `POST /obs/trace`, bật cùng khối `catalog:`. Người vận hành broker xem [Danh mục dịch vụ](/guides/broker-host#danh-muc-dich-vu).

## v0.41.0

*2026-10-18*

- **Danh mục dịch vụ:** lệnh mới `zenify catalog [id…]` in tên thật của từng service và datastore trên Loki (`app`, `host`), Tempo (`service.name`), Prometheus (`job`) và PostHog, cho cả prd và stg. Agent tra danh mục trước, chỉ tự dò khi danh mục không có. Nguồn là `catalog/services.yaml` trong repo monitoring, broker đọc từ GitHub và cache 5 phút. Xem [zenify catalog](/reference/cli/zenify_catalog).
  - `zenify catalog drift` so danh mục với label đang có thật trên Grafana và thoát mã 6 khi lệch. Dòng ERROR nghĩa là không đọc được nguồn đó, không phải lệch.
  - Exit code mới: 5 khi broker chưa có danh mục, 6 khi có drift. Id không có trong danh mục thoát mã 2.
- **Broker:** route mới `POST /catalog` và `POST /catalog/drift`, chỉ bật khi cấu hình broker có khối `catalog:` và secret `CATALOG_GITHUB_TOKEN`. Người vận hành broker xem [Danh mục dịch vụ](/guides/broker-host#danh-muc-dich-vu).
- **Agent tự dùng `db-read`, `redis-read`, `data run`:** git-guard bỏ các luật chặn host production và biến `_PRD`, vốn đã lỗi thời từ khi credential production do broker cấp. Agent không còn nhờ bạn chạy `!` để đọc dữ liệu hay chạy script. `zenify up --apply` cho ba lệnh này chạy không hỏi quyền và ngoài sandbox. Xem [Sandbox của Claude Code](/guides/broker-client#sandbox-cua-claude-code).
  - Chặn đọc `.zenify/.env` vẫn giữ và chặt hơn: bung dấu ngoặc nhọn như shell trước khi xét, áp luật lên lệnh bên trong `zenify data run`, chặn `--manifest` trên `db-read`/`redis-read`.
  - `zenify data run` có cả `--prd` và `--write` luôn hiện prompt xác nhận, kể cả khi bật bypass. Mọi lệnh `ssh` cũng luôn hỏi.
  - Khi thiếu key production, `zenify db-read --prd` chỉ sang broker thay vì `zenify env set`.

## v0.40.0

*2026-10-17*

- **Agent tự chạy script dữ liệu:** lệnh mới `zenify data run --stg|--prd [--write] [--lumi] -- <lệnh>` chạy script với credential do broker cấp, nạp vào bộ nhớ của tiến trình con, không ghi ra file và không cần ai dán credential. Agent tự chạy script đọc hoặc sửa dữ liệu, không còn nhờ bạn chạy `!`. Xem [Chạy script với credential broker](/guides/broker-client#data-run).
  - Ghi trên staging mở cho cả lead và dev; ghi trên production chỉ lead.
  - `--write` chỉ chạy khi cùng lệnh đó đã dry-run thành công trong 60 phút trước, mỗi lần dry-run dùng được một lần; sửa script sau dry-run thì phải dry-run lại. Thiếu dry-run, lệnh thoát mã 7 và in đúng lệnh dry-run cần chạy.
  - Dry-run nhận credential chỉ đọc; output che giá trị credential và host. Lần chạy `--write` ghi log cạnh script trong `docs/scripts/<repo>/`.
  - `--lumi` cấp thêm credential MySQL và Qdrant của lumi-agent.
- **Thay đổi phá vỡ:** manifest bỏ 5 key của lumi-agent (`LUMI_MYSQL_URL_STG/PRD`, `QDRANT_URL_STG/PRD`, `LUMI_APP_URL_STG`). `zenify up --apply` xoá chúng khỏi `.zenify/.env`; từ bản này broker cấp chúng qua `zenify data run --lumi`.
- **Broker:** endpoint mới `POST /creds`; secret ghi và secret lumi là tuỳ chọn trong cấu hình broker. Người vận hành broker xem [Secret ghi và lumi](/guides/broker-host#secret-ghi-lumi), và nâng cấp broker trước khi teammate cài bản này.
- `zenify doctor` có mục `broker-creds`: kiểm tra broker cấp được credential staging; broker cũ chưa có `/creds` thì mục này bỏ qua.

## v0.39.0

*2026-10-17*

- **Stacked PR:** plan lớn có thể chia thành stack PR của GitHub; agent dựng các lớp, review từng lớp và mở stack bằng `gh stack`, người merge từ dưới lên. `zenify up --apply` cài extension `gh-stack`. Xem [ship](/workflows/ship).
- **Credential broker:** dev không còn tự điền credential database, PostHog và tài khoản E2E. Kit lấy chúng qua broker của team, xác thực bằng tài khoản GitHub (`gh auth login`) thuộc org ZenifyAIContactCenter. Broker chạy sau HTTPS tại `broker.zenify.vn`. Xem [Dùng credential broker](/guides/broker-client).
  - `zenify db-read` (cả `--prd`) chạy qua broker, giữ nguyên mọi giới hạn chỉ đọc.
  - Lệnh mới `zenify redis-read` đọc Redis staging hoặc production, chỉ các lệnh đọc, có giới hạn kích thước kết quả.
  - `zenify e2e login|run --role <role>` và `zenify visual check --role <role>` dùng tài khoản E2E riêng của từng dev, do broker cấp.
  - `zenify up --apply` đăng ký MCP `zenify-grafana` (Loki, Prometheus, Tempo) và `zenify-posthog` trong Claude Code. Skill `/znf:fix` dùng chúng để lấy log, trace và latency.
  - `zenify broker token [--refresh]` và `zenify broker headers` lấy JWT của broker.
  - Hai role theo team GitHub: team `leaders` là lead, đọc như trên; team `zenify-team` là dev, trên production chỉ đọc được cấu trúc và plan (`explain` ở mức `queryPlanner`, lệnh mới `db-read indexes|stats`, `count` không có `--filter`, schema SQL không có `WHERE` hay subquery, Redis metadata), lệnh khác báo `lead_only`. Staging, MCP và tài khoản E2E mở cho cả hai role. `zenify doctor` và `zenify broker token` in role. Xem [Lead và dev](/guides/broker-client#lead-dev).
  - `zenify doctor` có mục `broker`: kiểm tra đăng nhập GitHub, quyền org và kết nối tới broker.
- **Thay đổi phá vỡ:** manifest bỏ 10 key mà broker thay thế (database, PostHog, E2E). Sau `zenify up --apply`, các key này không còn trong `.zenify/.env`; `zenify doctor` báo chúng là "không còn dùng" nếu file còn giữ.
- **Skill dùng log, trace, metric và PostHog có chủ đích:** trang tham chiếu chung `evidence-sources` chỉ cho agent nguồn nào trả lời câu hỏi nào, thứ tự tra theo triệu chứng (lỗi, chậm, queue, phía người dùng), cách nối log → trace → dữ liệu, và các ngõ cụt đã đo (Tempo chỉ giữ khoảng 2 ngày, tham số đúng của từng tool). `/znf:hotfix`, `/znf:fix`, `/znf:explain-plan`, `/znf:ground`, `/znf:gate`, `/znf:scout`, `/znf:ship`, `/znf:cook` và `/znf:e2e` dùng trang này thay cho `docker logs` hay truy cập database trực tiếp. Xem [hotfix](/workflows/hotfix) và [Đọc dữ liệu thật](/guides/read-real-data).
  - `/znf:hotfix` có bước kiểm tra sau deploy: xác nhận production đã chạy bản sửa, so hai cửa sổ thời gian bằng nhau quanh lúc deploy, và nhóm lỗi còn lại theo client để tách tab cũ chưa tải lại khỏi bản sửa không có tác dụng.
  - `/znf:explain-plan` trên production chỉ đọc `count`, `stats` và plan không thực thi.
  - `zenify db-read --target audit` đọc database audit qua broker.
  - `zenify redis-read` báo chính xác khi kết quả dạng range bị cắt.
- **Sửa lỗi:**
  - `wt rm` fetch `origin` trước khi kiểm tra merge, và nhận cả base mà `wt new` đã tách worktree ra: hotfix đã merge vào `release<N>` gỡ được mà không cần `--force`. Worktree tạo bằng bản cũ hơn chưa ghi base này.
  - `zenify ui-verify record --screen` nhận tên có `/` (tên route) thay vì báo lỗi.
- Người vận hành dựng broker theo [Dựng host credential broker](/guides/broker-host): image `zenify-broker` sau nginx và cert certbot, audit log từng lệnh theo GitHub login.

## v0.38.1

*2026-10-16*

- Skill mới `/znf:where`: tóm tắt task đang tới đâu (mục tiêu, pha, đã xong kèm bằng chứng, đang làm, bước tiếp theo với lệnh kit, blocker). Skill đọc state thật: SDD ledger, branch, worktree, PR và các agent đã dispatch; agent chưa có báo cáo bị ghi là INCOMPLETE. Skill chỉ đọc, không sửa gì. Dùng khi quay lại sau khi nghỉ hoặc sau khi phiên bị nén. Xem [`/znf:where`](/reference/skills/where).

## v0.38.0

*2026-10-15*

- Hook `git-guard` nay đủ an toàn để agent chạy ở chế độ bypass hoặc auto. Luật chặn áp ở mọi chế độ quyền, kể cả khi lệnh được bọc trong `timeout`, `nohup`, `env`, `bash -c`, `sh -c` hay `eval`. Xem [Quan sát và an toàn](/guides/observe-and-safety).
  - Force push bị chặn trên mọi branch: `--force`, `-f`, `--force-with-lease`, refspec `+…`.
  - Merge PR bị chặn: `gh pr merge` và `gh api … PUT …/merge`.
  - Xoá worktree bằng `--force` bị chặn: `wt rm --force`, `zenify wt rm -f`, `git worktree remove --force`.
  - Đọc `.zenify/.env` qua Bash bị chặn, kể cả qua redirect (`cat < .zenify/.env`), qua glob `.zenify/*` và qua mở rộng biến `$X_PRD`.
  - Lệnh nhắc tới host của một URL `*_PRD` trong `.zenify/.env` bị chặn. Thông báo chặn chỉ nêu tên key, không nêu host.
  - Khi thật sự cần force push hay merge, bạn tự gõ lệnh ở dấu nhắc bằng `!`.
- **Thay đổi phá vỡ:** `zenify env exec` không còn đưa key nhóm production (`*_PRD`) cho tiến trình con. Script cần key production thì bạn tự chạy ở shell của mình. Xem [Credential dev với zenify env](/guides/env).
- `zenify db-read --prd` đọc dữ liệu production bằng `MONGO_URL_PRD` hoặc `MYSQL_URL_PRD`, vẫn giữ mọi giới hạn chỉ đọc của `db-read`. Agent tự đọc được production, bạn không cần gõ lệnh hộ. Xem [Đọc dữ liệu thật](/guides/read-real-data).
- Manifest thêm key `MYSQL_URL_PRD` vào nhóm production.

## v0.37.0

*2026-10-15*

- `zenify up --apply` dựng `<workspace>/.zenify/.env` thành file có sẵn khung. Mọi key trong manifest luôn có mặt; key chưa có giá trị là dòng `KEY=` trống. Mỗi key có hai dòng comment: mô tả, rồi `Lấy:` cách lấy · phạm vi · có phải secret không · repo. Key xếp theo bốn mục Staging → Tooling → Production → Custom. Giá trị sẵn có không đổi; comment tự viết dạng `# KEY=...` được giữ ở mục Custom. Xem [Credential dev với zenify env](/guides/env).
- Manifest thêm ba key production `MONGO_URL_PRD`, `AUDIT_MONGO_URL_PRD`, `REDIS_URL_PRD`. Wizard, form `zenify env set` lượt đầu và `zenify doctor` bỏ qua nhóm production.
- **Thay đổi phá vỡ:** `OPENROUTER_API_KEY` rời manifest và thành key custom. Ai đang có key này chạy một lần `zenify env set OPENROUTER_API_KEY --desc "<mô tả>"`, nếu không `zenify doctor` báo key custom thiếu mô tả.
- Key kit từng ghi nhận (`envKeys` trong `.zenify/manifest.json`) mà rời khỏi manifest bị xoá cùng giá trị ở lần `up --apply` kế tiếp, chỉ khi manifest là bản nhúng trong binary và binary không cũ hơn bản đã ghi. Chạy với `--manifest` hoặc trong một kit checkout thì key được giữ và in `env: giữ <tên> — <lý do>`. Key custom không bao giờ bị xoá.
- Dry-run và màn hình kế hoạch của wizard in trước `env: thêm …`, `env: xoá …`, `env: giữ …`, `env: custom thiếu mô tả …`, trước khi ghi gì.
- Key gán nhiều lần trong `.env`: kit lấy giá trị không trống cuối cùng, các giá trị khác giữ lại thành dòng `# KEY=...` và báo `env: giữ giá trị trùng của <tên> dưới dạng comment`.
- `zenify env`: key trống tính là chưa đặt; `list` gắn nhãn `custom` thay cho `local`; `set` một key ngoài manifest bắt buộc `--desc` (trừ khi file đã có mô tả), và từ chối giá trị trống.

## v0.36.0

*2026-10-15*

- **Thay đổi phá vỡ:** năm key `MYSQL_HOST`, `MYSQL_PORT`, `MYSQL_USER`, `MYSQL_PASSWORD`, `MYSQL_DATABASE` được thay bằng một key `MYSQL_URL` dạng `mysql://user:pass@host:port/database`, cổng mặc định 3306. Ký tự `@ : / # ? %` và dấu cách trong user hoặc mật khẩu phải percent-encode, ví dụ `@` thành `%40`, `%` thành `%25`, dấu cách thành `%20`; hoặc nhập bằng `zenify env set MYSQL_URL`. `zenify up --apply` tự ghép năm key cũ trong `.zenify/.env` thành `MYSQL_URL` và xoá chúng; nếu `MYSQL_URL` đã có với giá trị khác, kit giữ nguyên và báo `env: bỏ qua MYSQL_URL — khác giá trị ghép từ MYSQL_*, xử lý tay`. `zenify db-read sql` báo lỗi nêu tên key và dạng đúng khi URL sai dạng, không in giá trị. Xem [Credential dev với zenify env](/guides/env#mysql-url).

## v0.35.0

*2026-10-14*

- **Thay đổi phá vỡ:** lệnh con `eval` của `zenify db-read` bị gỡ, vì lệnh này nhận code mongosh tự do. Thay bằng các lệnh có cấu trúc: `find`, `aggregate`, `explain` (cùng `collections`, `tables`, `doc`, `count`, `sql` đã có). Thay cho `distinct`: `zenify db-read aggregate <collection> --pipeline '[{"$group":{"_id":"$field"}}]'`. `--limit` mặc định 50, tối đa 200; một truy vấn chạy tối đa 30 giây. `sql` chỉ nhận một câu `SELECT`, `WITH`, `SHOW`, `DESCRIBE` hoặc `EXPLAIN` trong transaction READ ONLY, và từ chối comment, `\`, `INTO`, `FOR SHARE`, `LOCK IN SHARE MODE` ngoài chuỗi literal. Skill `/znf:ground` và `/znf:explain-plan` đã dùng cú pháp mới. Xem [Đọc dữ liệu thật](/guides/read-real-data).
- `zenify db-read explain` chạy không áp `--limit`, để executionStats phản ánh đúng số document truy vấn thật quét.
- Khi kết quả của `find`, `aggregate` hoặc `sql` bị cắt ở `--limit`, thông báo `… đã cắt ở <limit> dòng` ghi ra stderr, stdout chỉ chứa dữ liệu. Với `sql`, lệnh dừng tải ngay khi đủ `--limit` dòng, kể cả khi câu lệnh có `LIMIT` lớn hơn.
- Stdout của mọi lệnh `zenify db-read` tối đa 1 MiB. Quá mức này lệnh dừng ở ranh giới dòng, thoát mã 0 và ghi `… đã cắt ở 1048576 byte (giới hạn output)` ra stderr.
- `zenify db-read sql` từ chối ký tự xuống dòng nằm trong chuỗi literal; dùng `CHAR(10)` thay thế. Xuống dòng ngoài chuỗi vẫn dùng được. `SHOW CHARSET` và hàm `CHARSET()` chạy được.
- `zenify db-read` từ chối flag mà lệnh con không dùng, ví dụ `--filter` cho `doc` hay `--sort` cho `count`, thay vì lặng lẽ bỏ qua.
- `zenify db-read doc` in Extended JSON, ví dụ `{"$oid":"..."}` và `{"$date":"..."}`, giống `find` và `aggregate`.
- **Thay đổi phá vỡ:** credential cho tool dev và agent (`MONGO_URL`, `MYSQL_*`, `E2E_*`, `POSTHOG_API_KEY` và key riêng của repo) chuyển khỏi khối `env` của `settings.local.json` sang `<workspace>/.zenify/.env`, quyền 0600. `zenify db-read`, `zenify e2e`, `zenify visual` đọc từ file này; biến môi trường đã có sẵn trong tiến trình vẫn thắng nếu không rỗng. `zenify up --apply` tự chuyển key manifest sang file mới và xoá khỏi settings khi giá trị giống nhau; key có hai giá trị khác nhau được để nguyên và báo `env: bỏ qua <tên> — hai giá trị khác nhau, xử lý tay`. Hạ bản kit thì chạy `zenify env edit` rồi chép tay các key về khối `env`. Xem [Credential dev với zenify env](/guides/env).
- Lệnh mới `zenify env` (`list`, `set`, `edit`, `exec`): nhập ẩn key, mở file bằng `$EDITOR`, hoặc chạy script tay với key trong file mà output bị che giá trị secret từ 6 ký tự trở lên.
- `zenify up --apply` thêm luật deny `Read(//<workspace>/.zenify/.env)` (đường dẫn tuyệt đối) vào `~/.claude/settings.json` để agent không vô tình đọc file credential, ở mọi phiên kể cả phiên mở trong repo hay worktree; `zenify down --apply` gỡ luật của workspace đó và giữ luật bạn tự thêm. Wizard chỉ hỏi key toàn cục; key riêng của repo như `OPENROUTER_API_KEY` thêm bằng `zenify env set`.
- `zenify doctor` có mục `settings-env` (báo theo tên key còn nằm trong settings) và `env-file` (báo file quyền rộng hơn 0600 và key local chưa có mô tả).

## v0.34.1

*2026-10-14*

- `zenify up` nhận `message-hub-be` và `message-hub-web`, tên mới trên GitHub của `notification-hub-be` và `notification-hub-web`. Trước đây hai repo này hiện `SKIP:no-access` dù bạn vẫn có quyền. Đường dẫn trong manifest đổi thành `repos/message-hub-be` và `repos/message-hub-web`; bản clone cũ ở `repos/notification-hub-*` không được dời tự động, nên đổi tên thư mục bằng tay nếu không muốn `up` clone lại. Xem [Onboard workspace và repo](/guides/onboard-workspace).

## v0.34.0

*2026-10-14*

- Agent `spec-reviewer` mặc định chạy `opus` thay vì `fable`, để seat Team Standard không cạn hạn mức. Muốn soát spec bằng Fable, đặt `"ZNF_SPEC_REVIEW_MODEL": "fable"` trong khối `env` của `~/.claude/settings.json`; không đặt gì thì chạy `opus`. Xem [Chọn model](/concepts/model-routing#spec-reviewer).

## v0.33.2

*2026-10-14*

- `zenify wt new` đặt tên branch theo `git config user.name` (ví dụ `phuthuycoding/fix/<slug>`) thay vì phần trước `@` của `user.email`. Chưa đặt `user.name` thì vẫn lấy từ email, rồi tới `$USER`. Repo khai `user` trong `worktree.json` thì vẫn dùng giá trị đó. Ký tự không hợp lệ trong tên branch đổi thành `-`, nên `Nguyen An` thành `Nguyen-An`; muốn branch ngắn thì đặt `git config --global user.name <handle>`. Xem [Worktree theo slug](/concepts/worktree-per-slug).

## v0.33.1

*2026-10-14*

- `zenify up` không còn in hộp `WARNING: It looks like you are running 'npx playwright install'...` mỗi lần chạy. Khi Chromium đúng revision mà gói MCP ghim đã cài xong, `up` bỏ qua bước `npx playwright install` và in `playwright: chromium 1247 already installed for @playwright/mcp@0.0.83`. Thiếu bản nào thì vẫn cài như trước. Xem [Onboard workspace và repo](/guides/onboard-workspace).

## v0.33.0

*2026-10-13*

- `/znf:fix` dựng vòng phản hồi trước khi đoán: một lệnh có tên, đã chạy, đỏ đúng triệu chứng. Sau đó kit tự chọn seam, viết regression test đỏ rồi mới sửa, và báo cáo có dòng `Loop:` và `Regression:`. Secret, dữ liệu cá nhân khách hàng và id tenant/account được lọc ngay trong lệnh; request có tác dụng phụ chỉ chạy vào port của worktree hoặc môi trường local. Xem [/znf:fix](/workflows/fix).
- `/znf:hotfix` sửa và verify qua cùng vòng của `/znf:fix`. Bước chẩn đoán trên production chỉ dùng cách chỉ đọc, output đã lọc bí mật. Xem [/znf:hotfix](/workflows/hotfix).
- Implementer trong SDD theo luật chất lượng test: giá trị kỳ vọng lấy từ nguồn độc lập, chỉ mock ở ranh giới hệ thống, assert qua giao diện công khai. Phần không có giá trị kỳ vọng độc lập ghi `No TDD: <lý do>` kèm output chạy thật. Xem [/znf:cook](/workflows/cook).
- `/znf:review` đi qua bốn gate PRE, BUNDLE, REVIEW, VERIFY. T2 và T3 soát năm trục, trục `intent` thay `types` và so diff với ý định trong gói ship. T3 chạy cả năm reviewer bằng opus, không còn Workflow. Xem [Review và gate](/guides/review-and-gates).
- `/znf:ship` thêm mục "Rủi ro merge" vào thân PR. Gói review của `/znf:fix` và `/znf:hotfix` mang dòng `Loop:`/`Regression:`. Xem [/znf:ship](/workflows/ship).
- Brainstorming hỏi làm rõ theo lượt, tối đa 4 câu mỗi lượt, đáp án khuyến nghị đứng đầu, và kiểm module "sâu" khi thiết kế. Xem [/znf:cook](/workflows/cook).
- Description của skill và agent được rút gọn, tối đa 300 ký tự, có test chặn. Xem [Namespace znf](/concepts/znf-namespace).
- Skill mới `/znf:retro`, chỉ chạy khi bạn gõ. Nó gom bài học của phiên (điều phải đọc hay chạy mới biết, hoặc điều bạn đã sửa), mỗi bài một nơi lưu (check, rule, dòng `CLAUDE.md` hoặc memory). Bạn duyệt một lần đúng văn bản sẽ ghi; bí mật và dữ liệu cá nhân được loại bỏ. Xem [Chọn workflow](/workflows/).
- Asset của kit thống nhất "mở PR, không bao giờ merge". `finishing-a-development-branch` bỏ lựa chọn merge local, và `code-reviewer` không được gọi agent hay skill khác.

## v0.32.1

*2026-10-13*

- `zenify up` xoá file agent Codex mà kit đã gỡ (ví dụ `~/.codex/agents/architect.toml` còn sót sau v0.32.0) và in một dòng `removed retired Codex agent …`. Chỉ xoá file mang marker của kit; file agent bạn tự viết vẫn giữ nguyên.

## v0.32.0

*2026-10-13*

- Cách chọn model đổi sang quy tắc viết sẵn trong skill: implementer lấy model từ dòng `**Model:**` của task trong plan (mặc định `sonnet`, test fail lần 2 lên `opus`), investigator của `/znf:fix` theo vòng (`sonnet`, `opus`, rồi `opus` ở effort `xhigh`), review theo tier. Script `select-route` và skill `/znf:advisor` đã bị xoá; advisor native của Claude Code do từng người tự bật. Xem [Chọn model](/concepts/model-routing).
- Agent `architect` được thay bằng `spec-reviewer` (`model: fable`; model bị allowlist chặn thì chạy model kế thừa kèm cảnh báo, máy không có Fable chưa đo): brainstorming dispatch một lần sau bước tự soát spec, báo requirement thiếu, FR/SC không kiểm được, mâu thuẫn và tên chưa ground. Memo thiết kế giờ viết inline.
- `zenify up` và hook SessionStart xoá `ZNF_STRONG_MODEL` khỏi `~/.claude/settings.json` (mọi giá trị); `zenify rules lint` không còn cấm tên model mạnh trong `.md` của plugin.
- `zenify cost` không còn crash khi một file transcript không còn tồn tại (ví dụ symlink hỏng); số file bỏ qua được in ra.
- Knowledge hygiene (PR #154): lệnh `zenify docs sweep` (mặc định dry-run, `--dir` để chỉ rõ store) dọn plan đã build, handoff quá hạn và reference không còn link; `wt sweep` gọi nó sau khi dọn worktree đã merge. Hook `write-guard` (Claude) chặn ghi sai chỗ theo quy ước thư mục; `zenify doctor` thêm check `workspace-root` và `memory-index`. Research nháp ghi vào `docs/research`, ghi chú phiên ở lại `docs/notes`. Xem [Bố cục workspace](/concepts/workspace-layout).
- `/znf:ship` rút gọn thân PR: bỏ phần SC đã sửa và sổ deferred (PR #155).

## v0.31.1

*2026-10-12*

- `zenify up` ghim gói MCP Playwright ở `@playwright/mcp@0.0.83` và cài Chromium qua đúng gói đó, nên revision trình duyệt luôn khớp với MCP và chỉ tải lại khi kit nâng pin. Trước đây `up` đăng ký `@latest` rồi cài Chromium bằng một playwright khác, có ngày tải gần 600 MB mà MCP không dùng được.
- Registration cũ (`@latest` hoặc pin cũ, đúng cờ của kit) được `up` tự chuyển sang pin mới; registration có cờ riêng của bạn vẫn giữ nguyên. `zenify doctor` báo `mcp=legacy-default` cho tới khi chạy `up`.
- Tiến trình tải Chromium và output của `claude mcp add` / `codex mcp add` hiện thẳng trên terminal, không còn một dòng đứng yên nhiều phút.

## v0.31.0

*2026-10-12*

- Kit chạy được trên Codex, cạnh Claude Code. Khi máy có `codex` trên PATH, `zenify up` nối kit vào Codex: skill qua symlink `~/.agents/skills/znf` (cùng cây skill Claude đang dùng), hook vào `~/.codex/hooks.json` (sinh từ cùng bảng hook với Claude, xem cột Runtime ở trang [Hook](/reference/hooks)), 5 agent của kit thành `~/.codex/agents/*.toml`, và Playwright MCP đăng ký qua `codex mcp add`. Cuối lần chạy `up` in khối `Codex:` bốn dòng; máy không có `codex` chỉ thấy `Codex: không cài, bỏ qua`. `zenify down` gỡ đúng các mục kit đã ghi. Hướng dẫn: [Chạy với Codex](/guides/codex).
- Codex bỏ qua hook chưa trust mà không báo lỗi: sau `zenify up` lần đầu hoặc sau khi hook đổi, mở `codex`, gõ `/hooks` và chọn trust một lần.
- Trên Codex gọi skill bằng `$znf:<tên>` (ví dụ `$znf:fix`, `$znf:ship`); đối số là phần chữ đứng sau tên skill, nên các skill không còn dùng `$ARGUMENTS`. Codex không có hook `read-guard` và không có tool Workflow; `/znf:review` tầng T3 trên Codex chạy một lượt, không gom cụm.
- Chọn engine review: `zenify up --reviewer codex` đặt `ZNF_REVIEWER=codex` (mặc định `agent`), `zenify reviewer` in lựa chọn hiện tại và lý do. Với `codex`, `/znf:review` và bước review của `/znf:ship` chạy `codex review` thay cho agent reviewer; finding vẫn đi qua `review-verify` như trước.
- `/znf:ship` mở PR với body cố định: `## Nghiệm thu` (các SC của spec), `## Review còn mở` (các dòng deferred/parked từ ledger SDD), rồi phần tóm tắt và kiểm chứng.
- `zenify doctor` thêm năm check: `codex-hooks` (hook Codex của kit có đủ không), `reviewer` (engine đang chọn), `agents-md` (repo nào thiếu `AGENTS.md`), `shadow` (skill/agent/rule cá nhân trùng tên với kit), `context-budget` (tổng byte các file nạp mọi phiên, và từng `repos/<r>/CLAUDE.md` vượt 8 KiB, 200 dòng hoặc chứa cây thư mục). Các check này chỉ cảnh báo, không làm `doctor` fail.
- `route-log` ghi thêm `runtime` (`claude` hoặc `codex`) cho mỗi bản ghi.
- Repo kit có `AGENTS.md` cho Codex, trỏ về `ARCHITECTURE.md` thay cho `CLAUDE.md`.

## v0.30.0

*2026-10-07*

- `znf:ui-verifier` tự đăng nhập, không ai gõ mật khẩu vào trình duyệt nữa. Lệnh mới `zenify e2e login --url <app> | --port <port>` đăng nhập bằng `E2E_DOMAIN`, `E2E_EMAIL`, `E2E_PASSWORD` trong môi trường và ghi `~/.zenify/playwright/state.json` (quyền 0600). Agent nạp file này vào trình duyệt bằng `browser_set_storage_state`. Lệnh chỉ nhận origin localhost/loopback, và chạy được cả khi web trỏ API về hub local.
- Sau `zenify up`, verify UI trong auto mode không còn hỏi quyền:
  - Playwright MCP được đăng ký lại với `--isolated --caps=storage --output-dir ~/.zenify/playwright`. Đăng ký mặc định cũ của kit được tự chuyển sang dạng này; đăng ký bạn đã tự chỉnh được giữ nguyên, kèm cảnh báo.
  - `permissions.allow` trong `~/.claude/settings.json` có thêm các tool `mcp__playwright__*` mà verifier dùng, cùng `Bash(zenify e2e *)`, `Bash(zenify visual *)`, `Bash(zenify ui-verify *)`.
  - Nếu bật sandbox Bash, `sandbox.excludedCommands` có thêm `zenify e2e login *`.
  - Kit chỉ thêm những gì còn thiếu. Mục bạn đã tự xoá sẽ không bị thêm lại, và `zenify down` chỉ gỡ đúng các mục kit đã thêm.
- Nhiều session Claude chạy song song không còn giành nhau trình duyệt ("Browser is already in use"), vì mỗi session có trình duyệt riêng trong bộ nhớ.
- `zenify doctor` có thêm check `kit-permissions` (có `--fix`) và báo trạng thái đăng ký Playwright MCP.
- Bỏ `zenify release-report --unreleased`; `/znf:ship` không còn sinh lại `releases/unreleased.md` sau mỗi lần ship.

## v0.29.1

*2026-10-06*

- `zenify up` tự cài hook `git-guard`. Mỗi lần mở session cũng tự cài lại nếu thiếu. Trước đây `up` không cài guard, nên máy nào chưa tự chạy `zenify guard install` thì agent commit/push vào branch deploy mà không bị chặn. Máy đang thiếu guard sẽ tự có ở session đầu tiên sau khi cập nhật bản này.
- `zenify doctor` có hai check mới:
  - `git-guard`: báo khi thiếu hook. `zenify doctor --fix` tự gắn lại. Đây là check đầu tiên `--fix` thật sự sửa được.
  - `git-identity`: báo khi git không commit được vì thiếu `user.name`/`user.email`. Thiếu identity thì `zenify docs sync` không commit được và knowledge store ngừng đồng bộ.
- `zenify down` gỡ cả hook `git-guard`.
- `zenify guard install` (và việc tự cài ở trên) giữ nguyên phần còn lại của `~/.claude/settings.json`: không đổi thứ tự key, không escape `&&`, và không ghi đè khi `hooks` có kiểu lạ.
- `zenify docs sync` báo lý do thật khi git lỗi, thay vì chỉ `exit status 128`. Ví dụ: `commit error: exit status 128: Author identity unknown … fatal: unable to auto-detect email address`.
- `zenify wt new` đặt tên branch theo người đang chạy: phần trước `@` trong `git config user.email`, rồi `$USER` (Windows: `$USERNAME`), thay vì luôn là `namph/...`. Ký tự không hợp lệ trong tên branch được thay bằng `-`. `zenify wt config` in đúng giá trị này ở dòng `user`.

## v0.29.0

*2026-09-29*

- Port superpowers v6.4.2 vào znf, giữ nguyên ledger, `select-route`, fix-loop và UI-verify của kit.
- Plan ở mức quyết định. `writing-plans` ghi file, signature, đường dẫn và assertion của test cho mỗi bước; chỉ thuật toán khó mới kèm thân code. Mục "No Placeholders" đổi thành "What a Step Contains", thêm Review Focus và Proportion.
- Cổng duyệt plan mới trong `/znf:cook`:
  - Viết xong plan và chạy `/znf:analyze`, cook đưa đường dẫn plan cùng finding CRITICAL/HIGH rồi dừng chờ bạn duyệt.
  - Cook giờ có ba gate: thiết kế, spec, plan. Xem [/znf:cook](/workflows/cook).
- Mọi implementer của SDD chạy `sonnet`. Cùng một test fail lần 2 → `opus`, lần 3 → dừng và chạy investigator. SDD không còn đoán tier từ việc plan có chứa code hay không. Xem [Model routing](/concepts/model-routing).
- Implementer bắt buộc TDD: viết test từ assertion trong plan, thấy test fail rồi mới implement, chạy cả suite của project và báo tên test fail không do mình gây ra.
- `/znf:brainstorming`:
  - Bước đầu viết lại hiểu biết chung, tách điều bạn nói với điều agent giả định, và chờ bạn sửa.
  - Mỗi lần duyệt chỉ duyệt đúng stage vừa trình bày; duyệt ý tưởng không có nghĩa là duyệt artifact chưa tồn tại.
- Sửa lỗi script SDD không chạy sau `zenify skills sync`. Các file cài ở mode 0600, không có quyền thực thi; nay mọi script đều được gọi qua `bash`.
- Review và ship tính diff từ `git merge-base <baseRef> HEAD`. Khi base đã đi tiếp, review không còn thấy những file xoá giả.
- Reviewer doctrine:
  - Spec là bản định hướng.
  - Bảo mật, phân quyền, an toàn dữ liệu và vỡ hợp đồng luôn là lỗi.
  - Điều không đủ căn cứ để phán ghi vào khối `Declined:`, ngoài `findings[]`. Xem [Review và gate](/guides/review-and-gates).
- Script SDD `review-package` dừng với exit 3 khi range sai. `sdd-workspace` ghi marker `plan-path` để hai plan trùng tên file không dùng chung workspace, và báo lỗi thay vì lặp vô hạn khi `.znf/sdd` không ghi được.

## v0.28.0

*2026-09-28*

- Kit hỗ trợ repo Python.
- `mechanical-gate` của `/znf:review` và `/znf:ship` có nhánh Python cho repo có `pyproject.toml`, `setup.py`, `setup.cfg` hoặc `requirements*.txt`:
  - Các file `.py` thay đổi được kiểm cú pháp bằng `compileall`, ưu tiên `.venv/bin/python`, sau đó `python3`. Lỗi cú pháp là CRITICAL và chặn ship.
  - Nếu repo cấu hình ruff hoặc flake8, gate chạy thêm linter đó. Lint fail là HIGH.
  - Repo không cấu hình linter chỉ nhận một ghi chú LOW.
  - Trước đây một diff Python đi qua gate mà không được kiểm gì. Xem [Review và gate](/guides/review-and-gates).
- `zenify db-perf` nêu rõ những file nó chưa quét được. Scanner chỉ đọc query Mongo trong JS/TS; diff có file `.py`, `.java`, `.kt`, `.go`, `.rb`, `.php` hoặc `.cs` được liệt kê kèm dòng `coverage: unsupported stack`. Bản `--json` có thêm field `unscanned_files` và luôn ra JSON, kể cả khi diff không có query. `/znf:explain-plan` đọc field này, nên không còn báo "no query in this diff" cho một diff Python.
- `/znf:run` có cách chạy app không phải Node: `docker compose` hoặc ASGI chạy trực tiếp, kèm dấu hiệu nhận biết app đã sẵn sàng. `portEnv` chỉ có tác dụng khi app đọc biến đó.
- `manifest/repos.yaml` khai được `secretKeys` riêng cho từng repo:
  - `zenify up --apply` thêm các key còn thiếu (giá trị rỗng) vào `.claude/settings.local.json` của repo đó, cả khi repo đã onboard từ trước.
  - Giá trị có sẵn không bị đọc, đổi hay xoá.
  - Repo không thiếu key nào thì file không bị ghi lại.
  - `lumi-agent` khai `LUMI_MYSQL_URL_STG`, `LUMI_MYSQL_URL_PRD`, `QDRANT_URL_STG`, `QDRANT_URL_PRD`, `LUMI_APP_URL_STG` và `OPENROUTER_API_KEY`.
  - Xem [Onboard workspace và repo](/guides/onboard-workspace).

## v0.27.0

*2026-09-25*

- `zenify up` ghim model mặc định của workspace là `claude-opus-5-5[1m]` (Opus 5.5, 1M context) thay cho `claude-opus-4-8`. Giá trị này bị ghi đè mỗi lần apply, nên workspace nào chạy `zenify up` sau khi nâng kit đều chuyển sang model mới; `/model` hoặc `--model` theo từng phiên vẫn override được. Quay lại bản cũ trong một phiên: `/model claude-opus-4-8`. Xem [Chọn model](/concepts/model-routing).

## v0.26.0

*2026-09-21*

- Chọn model cho subagent theo đặc điểm task, không theo cảm nhận của agent: script `select-route` nhận site (`architect`, `investigator`, `implementer`, `reviewer`, `manual`) và số liệu (số repo, chạm contract chia sẻ, vòng thứ mấy, test fail mấy lần), trả về model và lý do; skill in lý do lên báo cáo. Xem [Chọn model](/concepts/model-routing).
- Model mạnh của máy đọc từ env `ZNF_STRONG_MODEL` (`fable` hoặc `opus`; thiếu hoặc khác → `opus`, không cảnh báo). `zenify up` ghi `opus` vào `~/.claude/settings.json` khi chưa có, `zenify down` gỡ giá trị mặc định. Teammate dùng Pro không bị dispatch tới model account không có. `zenify rules lint` từ chối tên model mạnh viết trực tiếp trong `.md` của plugin.
- Agent `architect` cho brainstorming tier architectural: chỉ dispatch khi một gate fire (từ 2 repo, contract chia sẻ, contract mới, vùng critical), một lần mỗi cook, viết memo mười mục; spec lấy Approach, Blast-radius, Flow, Rollback từ memo. Không gate nào fire thì memo viết inline. Xem agent `architect` (đã thay bằng `spec-reviewer` ở v0.32.0).
- Skill `/znf:advisor` (đã bỏ ở v0.32.0): ý kiến thứ hai từ model mạnh trong context mới cho câu hỏi bất kỳ, gọi tay hoặc bằng cụm chữ tường minh; thay cho việc đổi model cả session. Xem `/znf:advisor`.
- `/znf:fix` đếm `ROUND` trong ship-pack; investigator vòng 1 chạy sonnet, vòng 2 opus với context mới, từ vòng 3 model mạnh kèm log và các giả thuyết đã loại.
- SDD chọn tier implementer bằng độ cụ thể của plan (`SPEC=code` → haiku, prose → sonnet) và số lần cùng một test fail (lần 2 → opus kèm brief lỗi, lần 3 → dừng implement, chạy investigator). Escalation đổi tier, không đổi effort.
- Review T3 hai lần liên tiếp không shippable trên cùng branch → reviewer lên model mạnh; `zenify review-log` ghi thêm `branch` để tính streak.
- Lệnh `zenify route-log` đọc log calibrate ở `.znf/route-log/` (`--since`, `--json`): số route theo site, gate đã fire, tỉ lệ architect đổi quyết định. `zenify cost` in thêm token thinking của session chính và các mức effort đã gặp. Xem [`zenify route-log`](/reference/cli/zenify_route-log).
- Fork skill (`research`, `analyze`, `scout`, …) ghim sonnet thay vì kế thừa model session; `zenify analyze` ghi metric của plan vào route-log; writing-plans nhắc ở bước tách task cách ghi plan đủ cụ thể để implementer chạy tier rẻ.

## v0.25.0

*2026-09-21*

- Bảy coding skill theo stack (`mongo-data-safety`, `sql-data-safety`, `mongoose-modeling`, `service-integration`, `express-service-patterns`, `nestjs-patterns`, `react-patterns`) chuyển vào plugin `znf`, gọi bằng `znf:<name>`. Không còn chép per-repo: `zenify skills install` giờ **gỡ** bản cũ trong `.claude/skills/` theo manifest, giữ skill dev tự thêm. Xem [Namespace znf](/concepts/znf-namespace).
- Route domain skill trong workflow thay vì trông vào lời nhắc: bảng `_shared/skill-routing` ánh xạ tín hiệu trong task (chạm Mongo, SQL, schema, pub/sub, Express, NestJS, React) sang skill; mỗi task trong plan khai tag `_Skills:`; `/znf:ground` thêm bước route; implementer của SDD invoke skill trước lần sửa đầu.
- `zenify analyze` báo HIGH `missing-skills` (task thiếu tag hoặc tag rỗng) và `unknown-skill` (tên không phải `none`, `znf:<skill>` hay `<repo>-conventions`). Xem [Spec, plan và kiểm tra](/guides/spec-and-plan).
- `/znf:research`: brief gửi worker và verifier luôn tiếng Anh, kể cả khi câu hỏi gõ tiếng Việt. Worker ghi claim tiếng Anh, chỉ báo cáo cuối theo ngôn ngữ project.
- Bỏ task list của harness (`TodoWrite`/`TaskCreate`) khỏi mọi skill: mỗi lệnh là một lượt API riêng, đo được 7 đến 18% chi phí lượt tool. Tiến độ theo ledger file của skill. Xem [Ngân sách context](/concepts/context-budget#task-list-của-harness-tắt).
- Quy tắc chung trong `artifact-style`: văn bản máy đọc (brief subagent, commit, memory, rule) luôn tiếng Anh; lead chạy fork không được truyền ngôn ngữ của người dùng xuống worker.

## v0.24.0

*2026-09-20*

- Skill `/znf:research`: research có kiểm chứng, chạy tách context. Worker tìm và trích dẫn, verifier tải lại từng URL, chỉ hàng `VERIFIED` được dùng. Báo cáo ghi vào `docs/reference/`, trả về tóm tắt ≤ 40 dòng. Xem [Research có kiểm chứng](/concepts/research).
- Brainstorming thêm bước **Research check**: checklist năm mục, một mục đúng thì gọi `/znf:research` trước khi đề xuất phương án.
- `/znf:cook` chạy trong một session từ đầu tới ship. Bỏ hai điểm dừng đổi session sau plan và sau implement.
- Site có checklist [Cắt release](/guides/release#cắt-release-cho-zenify-kit) và trang Changelog này. Rule `kit-release-docs` trong knowledge store yêu cầu cập nhật trang viết tay trong cùng PR đổi hành vi.

## v0.23.0

*2026-09-20*

- Hook `read-guard` chặn lệnh Read quá lớn trước khi nó vào context, kèm gợi ý đọc từng phần.
- Meter chỉ hỏi một lần khi session nặng, rồi im lặng.
- Statusline tô màu `ctx%`: vàng từ 50, đỏ từ 80.
- Mọi dispatch subagent trong skill đều nêu cap trả về 40 dòng.
- Trang [Ngân sách context](/concepts/context-budget) giải thích ba đòn bẩy trên.

## v0.22.2

*2026-09-19*

- `zenify cost --by-skill`: bảng token theo skill (số lần gọi, token, Mtok mỗi lần), tính cả token của session chính.
- Sửa đếm trùng token: transcript ghi một dòng cho mỗi content block nên số cũ cao khoảng 2,4 lần.

## v0.22.1

*2026-09-19*

- Điểm dừng đổi session trong cook hỏi trước thay vì ép chuyển.
- Model gọi lại được `cook`, `ship`, `run`, `sweep` (bản trước vô tình chặn).
- Gỡ skill `onboard-project` không còn dùng.

## v0.22.0

*2026-09-18*

- Token diet: mỗi skill tối đa 8 KB, skill hỏi đáp chạy fork, bảng harness-tools dùng chung.
- Cook ba pha, review hai lớp, subagent mặc định sonnet, meter đưa lời khuyên khi session nặng.
- Lệnh `zenify cost`: token đi đâu, đọc từ transcript Claude Code trên máy.
