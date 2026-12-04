# مرحله جدید: Shared CLI/API Preflight — 2026-12-01

## هدف و منبع V1

در V1 فایل `api/handler.go` درخواست `/patch` می‌گرفت، `StartUpdate` آرشیو را باز می‌کرد، دو Release آخر `package.json` را می‌خواند، `utils.GetPackageDiff` کامپوننت‌های تغییریافته را انتخاب می‌کرد و `scripts/update/update.go` Workflow پنج سرویس را اجرا می‌کرد.

در این مرحله V2 فقط **مرحله آماده‌سازی/Preflight** را به یک `application.Service` مشترک منتقل کرده؛ هنوز Update واقعی یا HTTP `/patch` اجرا نمی‌کند. این تصمیم برای جلوگیری از اجرای ناایمن قبل از Backup و Recovery است.

## مسیر جدید

```text
Cobra "patch bundle-preflight" ----+
                                    +--> application.Service.Preflight
HTTP POST /v1/preflight -----------+          |
                                               v
                               Verify Bundle + Linux Target
                                               |
                                               v
                           Exact installed component versions
                                               |
                                               v
                              Strict ordered upgrade only
                                               |
                                               v
                       orchestrator.BuildExecutionPlan (dry-run)
```

کدهای جدید:

- `internal/application/preflight.go`: DTOهای `PreflightRequest` و `PreflightResult`؛ بررسی مشترک OS، Bundle، نسخه واقعی هر کامپوننت و ساخت Execution Plan
- `cmd/bundle_preflight.go`: تبدیل Flagهای تکرارشونده `component=path` به Request مشترک
- `internal/api/handler.go`: HTTP API فقط خواندنی، Bearer Authentication، JSON محدود و دقیق
- `cmd/serve.go`: سرویس Loopback روی `127.0.0.1:8089`، با `TOOLBOX_API_TOKEN` و Timeoutهای HTTP
- `internal/application/preflight_test.go`: تست Integration از دو Git Tag تا Bundle واقعی و Version Preflight
- `internal/api/handler_test.go`: تست احراز هویت، JSON نامعتبر و عدم انتشار endpoint نصب

## CLI

```powershell
go run . patch bundle-preflight .\bundle.tar.gz --version-file baadbaan=C:\\path\\version.txt --version-scheme baadbaan=semver
```

برای هر کامپوننت تغییرکرده باید `--version-file name=path` بدهی؛ نبودن حتی یک کامپوننت خطاست. `--version-scheme` اختیاری و پیش‌فرض `auto` است. Tagهای غیرقابل‌مرتب‌سازی (opaque) عمداً به صورت امن رد می‌شوند.

**نکته توسعه روی Windows**: Preflight یک Bundle ویژه Linux روی Windows باید fail شود؛ برای تست end-to-end در Go از Host تزریقی استفاده شده و برای استقرار باید روی Linux واقعی اجرا شود.

## API آزمایشی فقط روی localhost

```powershell
$env:TOOLBOX_API_TOKEN = "replace-with-a-long-random-secret-at-least-24-characters"
go run . serve --listen 127.0.0.1:8089
```

HTTP `GET /v1/health` و `POST /v1/preflight` هر دو نیازمند `Authorization: Bearer <token>` هستند. نمونه بدنه درخواست:

```json
{
  "bundle_path": "/opt/patches/update.tar.gz",
  "version_files": {"baadbaan": "/opt/baadbaan/version.txt"},
  "version_schemes": {"baadbaan": "semver"}
}
```

API روی همه Interfaceها باز نمی‌شود. برای دسترسی از راه دور نیاز به TLS Reverse Proxy و مدیریت هویت سازمانی است. **API نصب، Backup، Update و Recovery ندارد.**

## بررسی‌های ضروری قبل از استقرار

1. این سرویس در مرحله Preflight مسیر Bundle را دوبار باز می‌کند (Verify + Parse). برای استفاده عملیاتی باید Snapshot ثابت و Artifact امضاشده داشته باشیم.
2. Version Guard باید دقیقاً قبل از شروع هر عملیات تغییر دهنده، همراه Lock و نسخه نصب‌شده دوباره اجرا شود.
3. Tagهای Opaque در V1 با Git ancestry هنگام Build قابل تأییدند، اما در Preflight سرور هنوز منبع قابل اعتماد برای ترتیب ندارند؛ بدون شواهد قابل اعتماد رد می‌شوند.
4. امکان تغییر داده‌های Runtime بین Preflight و Apply وجود دارد؛ استفاده از نتیجه Preflight به‌تنهایی مجوز نصب نیست.
5. API Bearer روی Loopback برای توسعه است. قبل از استقرار واقعی باید کنترل دسترسی، TLS، Rate Limit، لاگ امن، و مسیرهای مجاز فایل‌ها مشخص شوند.
6. کد `scripts/update/update.go` در V1 کانال‌های بدون Buffer، WaitGroup و Goroutineهای هم‌زمان دارد؛ هنگام انتقال باید از Context cancellation و Worker Pool با Resource Lock استفاده کنیم، نه کپی مستقیم.
7. همه Backupها (فایل، دیتابیس، config و سایر Workflowهای V1) باید به مسیر `/tmp` با زیرپوشه خصوصی منتقل شوند، با سیاست Retention و Recovery بعد از Crash.

## تست‌های توسعه

```powershell
git pull --ff-only origin feature/runtime-config-platform-foundation
go test -count=1 ./...
go test -race ./...    # if CGO-enabled toolchain is installed
go vet ./...
go build ./...
go run . patch bundle-preflight --help
go run . serve --help
```

تست‌ها هنوز در Windows کاربر یا CI اجرا نشده‌اند؛ تا مشاهده PASS نباید آنها را کامل تأیید کرد.
