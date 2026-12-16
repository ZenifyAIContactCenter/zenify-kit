---
title: Module strict và profile
---

# Module strict và profile

Code mới của một repo không có nợ cũ, nên gate cho nó không có baseline: warning là lỗi, mỗi lần tắt một luật phải nêu luật và lý do. Kit gói các luật đó thành profile cho từng ngôn ngữ, và `zenify module new` dựng sẵn một module đã qua gate.

## Khi nào dùng

Dùng khi thêm một thư mục code mới vào repo (lệnh tạo `.github/modules.json` nếu chưa có), hoặc khi cần biết gate của một module `*-strict` chạy gì. Code cũ đi theo profile `*-ratchet`: profile này không sinh config, lệnh nằm trong `commands` của manifest.

## Tạo một module mới

```bash
zenify module new services/billing --lang python
```

Lệnh tạo config sinh từ profile, `AGENTS.md`, code mẫu với một test thật, lockfile, và thêm vào `.github/modules.json` một dòng module cùng các file không phải code của module (`AGENTS.md`, `package.json`, `go.mod`) trong `nonCode`, để `zenify modules check` xanh ngay khi module được commit. `<path>` phải là một thư mục dưới gốc repo, không phải chính gốc repo, và mỗi tên thư mục bắt đầu bằng chữ hoặc số rồi chỉ dùng chữ, số và `. _ @ + -`. Config sinh ra nằm trong thư mục đó: thư mục của module là phần của glob `include` trước ký tự wildcard đầu tiên, và mọi glob của module phải cho cùng một thư mục. Module strict luôn dùng lệnh của profile; trường `commands` trong manifest chỉ có nghĩa với profile `*-ratchet`. Chi tiết cờ ở [`zenify module new`](/reference/cli/zenify_module_new).

Hiện có bốn ngôn ngữ: `python`, `typescript`, `go`, `shell`. Ngôn ngữ khác chưa có profile; thêm một ngôn ngữ là một PR vào zenify-kit thêm profile của nó.

## Một profile strict chạy gì

Bảng dưới ghi lệnh của từng bước như chạy trong thư mục module. Chuỗi `run` mà `zenify modules plan` trả về đã có `cd <thư mục module>` ở đầu: runner chạy nguyên chuỗi đó từ gốc repo bằng `sh -c`, không `cd` trước. Ngưỡng dưới đây là điểm xuất phát, chỉnh theo số đo.

| Profile | Bước | Luật và ngưỡng |
|---|---|---|
| `python-strict` | `layout` | file `.py` chỉ nằm trong `src/` và `tests/`; chỗ khác không có bước nào quét tới nên bị chặn. Bước đọc danh sách file của git (đã track, hoặc chưa track mà không bị gitignore), nên `build/x.py` đã commit vẫn bị bắt còn venv hay thư mục build nằm trong `.gitignore` thì không; cần chạy trong một git checkout |
| | `suppressions` | không có `# noqa`, `# ruff:`, `# type: ignore`, `# pyright:`, `# pragma: no cover` (và `no branch`), `lizard forgive` trong `src/` và `tests/`: ngân sách suppress inline bằng 0, muốn tắt luật thì dùng `exceptions` có lý do và hạn; cũng từ chối `whitelizard.txt`, `.jscpd.json` và khóa `jscpd` (dạng object) trong `package.json` của thư mục module |
| | `lint` | ruff `select = ["ALL"]` trừ `D`, `COM812`, `ISC001`, `CPY`; `RUF100` (noqa thừa) bật; mccabe tối đa 10; tối đa 6 tham số, 10 nhánh, 50 câu lệnh |
| | `type` | basedpyright `typeCheckingMode: all`, `failOnWarnings`, `reportIgnoreCommentWithoutRule`, `reportUnnecessaryTypeIgnoreComment` |
| | `test` | pytest `--strict-markers`, `xfail_strict`, `filterwarnings = error`, coverage nhánh từ 80% |
| `typescript-strict` | `pins` | devDependency trong `package.json` đúng version profile ghim |
| | `layout` | file `.ts`/`.js` chỉ nằm trong `src/` và `tests/` (trừ `eslint.config.mjs`, `vitest.config.ts` do profile sinh); cũng đọc danh sách file của git như bước `layout` của Python |
| | `type` | `tsc` với `strict`, `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes` |
| | `lint` | typescript-eslint `strictTypeChecked`, `--max-warnings 0`, cấm `@ts-ignore`, `eslint-disable` thừa là lỗi |
| | `dead-code` | knip, entry là `src/index.ts`, quét `src/**/*.{ts,tsx,mts,cts}` |
| | `test` | vitest, coverage từ 80% |
| | `suppressions` | cấm `@ts-nocheck`, `v8 ignore`, `c8 ignore`, `istanbul ignore`, `node:coverage`, `lizard forgive`, comment cấu hình `/* eslint ... */`; mỗi `eslint-disable` phải nêu luật và lý do sau `--`; từ chối `whitelizard.txt`, `.jscpd.json` và khóa `jscpd` (dạng object) trong `package.json`; `src/` và `tests/` phải có đủ |
| `go-strict` | `lint` | golangci-lint v2 `default: all` trừ một danh sách có lý do ghi ngay trong config; `nolintlint` đòi tên linter và giải thích, không cho directive thừa; gocognit tối đa 15; gofumpt, goimports |
| | `test` | `go test -race`, coverage từ 80% |
| | `suppressions` | cấm `lizard forgive` trong module; từ chối `whitelizard.txt`, `.jscpd.json` và khóa `jscpd` (dạng object) trong `package.json` |
| `shell-strict` | `lint` | shellcheck bật mọi check tùy chọn (`enable=all`); mặc định shellcheck báo cả mức `style`, và mọi phát hiện đều làm bước fail |
| | `suppressions` | cấm mọi comment `# shellcheck disable=`: muốn tắt một luật thì dùng `exceptions` (sinh vào `.shellcheckrc`) |
| | `test` | chạy từng `tests/*_test.sh` |

Python, TypeScript và Go còn hai bước chung: `complexity` (lizard, CCN tối đa 10, hàm dài tối đa 60 dòng, tối đa 6 tham số) và `duplication` (jscpd, trùng lặp tối đa 3%).

## Sửa config và tắt một luật

Config sinh ra có dòng đầu `generated by zenify modules from <profile>@<version>`. Đừng sửa tay: CI render lại và so từng byte. Muốn tắt một luật cho cả module, thêm vào `exceptions` của module trong `.github/modules.json`:

```json
{"rule": "ANN401", "reason": "payload JSON không có kiểu cố định", "expires": "2027-06-30"}
```

rồi chạy `zenify modules render`. Luật phải thuộc một tool của profile (mã ruff như `PLR0911`, luật basedpyright như `reportAny`, luật eslint, tên linter của golangci-lint, mã `SCxxxx` của shellcheck); luật lạ, luật trùng, `reason` rỗng, nhiều dòng, dài quá 200 ký tự hoặc có ký tự không in được (dấu ngắt dòng Unicode, ký tự điều khiển) làm render báo lỗi, không bị bỏ qua im lặng. Render chỉ kiểm hình dạng của mã luật; một mã đúng dạng nhưng không tồn tại (như `PLR9999`) sẽ do chính tool báo lỗi khi chạy gate. Có luật không được tắt: ngưỡng độ phức tạp mà lizard cũng giữ (`C901`, `PLR0912`, `PLR0913`, `PLR0915`), các luật canh suppress (`RUF100`, `PGH003`, `reportIgnoreCommentWithoutRule`, `reportUnnecessaryTypeIgnoreComment`, `@typescript-eslint/ban-ts-comment`, `nolintlint`) và `gocognit`. Ngưỡng của lizard, jscpd và coverage không có ngoại lệ trong manifest, và cũng không sửa được bằng comment trong code hay file cấu hình riêng: bước `suppressions` chặn các comment và file đó, còn `pytest.ini` trỏ coverage về chính nó nên `.coveragerc` không có tác dụng.

## Cài tool để chạy gate

Bước nào cần tool ngoài thì có danh sách tool kèm version ghim. Tên tool có dạng `<cách cài>:<gói>`: `pip:ruff` là `pip install ruff==<version>`, `npm:jscpd` là `npm install -g --ignore-scripts jscpd@<version>`, `go:<đường dẫn gói>` là `go install <đường dẫn gói>@v<version>`. Python cài vào cùng interpreter với dependency của module, vì basedpyright đọc import từ đó. Với mọi ngôn ngữ, runner cài đủ tool của kế hoạch, kể cả lizard (pip) và jscpd (npm) cho module Go và TypeScript. Version luôn chính xác: ba số (`1.2.3`), hoặc bốn số với gói như `shellcheck-py` (`0.11.0.1`), không phải khoảng hay tiền tố. Riêng `tsc`, `eslint`, `knip` và `vitest` của module TypeScript nằm trong devDependency của module, được cài bằng `npm ci` và bước `pins` kiểm đúng version; lizard và jscpd của module đó vẫn là tool cài ngoài.
