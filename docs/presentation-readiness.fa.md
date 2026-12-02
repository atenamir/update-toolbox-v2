# Update Toolbox V2 — راهنمای مرور فنی و ارائه

**نسخه گزارش:** ۱۴۰۵/۰۹/۱۱ (۲۰۲۶-۱۲-۰۲)  
**برنچ:** `feature/runtime-config-platform-foundation` — Draft PR #5 به `develop`  
**وضعیت:** در حال توسعه و آزمایش؛ **غیرمجاز برای استقرار مشتری و غیرمجاز برای ادعای تکمیل V1 parity**.

## هدف و نیازمندی مدیر

ابزار Update Toolbox V2 با زبان Go باید هم **CLI** و هم **API** داشته باشد، منطق V1 را حفظ کند، از تغییر نسخه به پایین‌تر **بدون هیچ استثنا** جلوگیری کند، دستورات قابل تنظیم در **JSON Configuration** داشته باشد، روی Linux Host اجرا شود و با سرویس‌های Docker Compose بادبان هماهنگ باشد. تمام عملیات باید پیش از تغییر وضعیت Backup قابل‌بازیابی و Journal/Lock پایدار داشته باشند.

### معماری مورد تأیید
```text
Linux Host
 ├─ update-toolbox (Cobra CLI + loopback authenticated HTTP API)
 ├─ /var/lib/update-toolbox/state (journal and exclusive lock, persistent)
 ├─ trusted bundle and version inventory (JSON configuration)
 └─ docker compose
     ├─ baadbaan PHP + MariaDB
     ├─ technical PHP + MariaDB
     └─ other platform components
```
خود Toolbox کانتینری نیست. مسیرهای `storage/app` باید از inventory قابل‌اعتماد و مسیر واقعی Host یا Volume مشخص شوند؛ حدس زدن Mount Path ممنوع است.

## V1 — توالی عملیاتی استخراج‌شده از سورس

**Baadbaan:** حفظ `vmanager.json`، تنظیم Permission، بکاپ Git، دامپ MariaDB، config clear، Extract Patch، composer dump-autoload، config clear، migrate، view clear، بازیابی `vmanager.json`، config clear، config cache، Permission، restart.

**Technical:** مشابه Baadbaan به‌جز مراحل `vmanager.json`، و در صورت نبود مسیر سرویس skip می‌شد.

**Docker:** بکاپ Git، extract فایل‌ها، Supervisor reload. **Toolbox:** بکاپ Git، extract. **Discovery:** بکاپ Git، extract و restart، با وضعیت ناقص بکاپ در V1.

دستورهای Docker/Laravel در V1 به فرمان shell یا ابزارهای کمکی وصل بودند. در V2 فرمان‌های اپراتور باید argv صریح داشته باشند و از Shell String Interpolation پرهیز کنند.

## وضعیت واقعی قابلیت‌ها

| نیازمندی | پیاده‌سازی فعلی | وضعیت عملیاتی |
|---|---|---|
| CLI Cobra | `cmd/` | اجرا شده / آزمایشگاهی |
| Read-only HTTP API با Bearer Token | `internal/api/` | پیاده‌سازی؛ به مسیرهای approved محدود شده |
| JSON Commands + Workflows | `runtimeconfig.Config.Commands/Workflows` و `internal/workflow/` | خواندن، اعتبارسنجی، ترتیب و Runner؛ integration محدود |
| نمونه فرمان‌های Laravel/Compose | `examples/workflows.host-linux.json` | الگو؛ service/path باید در سرور تأیید شوند |
| No Downgrade | `internal/version/version.go` | ممنوع حتی با `AllowDowngrade=true` |
| Bundle SHA256 + Target + Installed Version Preflight | `internal/patch/`، `internal/application/` | تست‌های واحد + Preflight |
| فایل Patch backup و Recovery copy | `internal/patch/` | آزمایشگاهی |
| SQL + storage/app مشترک | `internal/servicebackup/`، `CreateFromHostDocker` | WSL Native Restore پاس شده؛ Docker Host adapter با Fake Docker تست‌نویسی شده ولی تست نهایی جدید هنوز در انتظار است |
| Journal + Lock پایدار | `internal/orchestrator/` | منطق و فایل‌ها؛ مسیر پیش‌فرض عملیاتی هنوز provision نشده |
| Durable execution coordinator | `internal/engine/` | مبتنی بر interface؛ واقعی وصل نیست |
| اجرای فرمان‌های JSON از CLI | `workflow run-lab` | فقط WSL lab، نیازمند backup و Preflight |
| اجرا/rollback واقعی روی سرویس مشتری | پیاده‌سازی کامل نشده | **مسدود** |
| اجرای API برای Apply واقعی | پیاده‌سازی نشده | **مسدود** |

**Adapter جدید برای محیط Host:** `internal/runtimeconfig/services.go` یک Inventory مورد تأیید برای Compose File، مسیر واقعی `storage/app` و DB Service تعریف می‌کند. رمز دیتابیس در JSON ذخیره نمی‌شود و تنها نام متغیر محیطیِ رمز ثبت می‌شود. `service-backup-lab` فقط در WSL آزمایشی فعال است.

**نکته امنیتی:** Hashهای داخل Artifact صحت داده را کنترل می‌کنند، اما جایگزین امضای Artifact و Provenance نیستند. Backup SQL هم به‌تنهایی تضمین Snapshot هماهنگ با فایل‌ها نیست.

## نمونه دستورات ارائه

```powershell
go run . version
go run . config check --file examples/workflows.host-linux.json
go test -count=1 ./...
go vet ./...
```

برای نمایش `workflow plan` ابتدا باید bundle واقعیِ معتبر با OS Target و Version Fileهای آزمایشیِ منطبق فراهم باشد:

```bash
update-toolbox workflow plan /opt/update-toolbox/lab-bundles/update.tar.gz \
  --config /opt/update-toolbox/config.json \
  --component baadbaan \
  --version-file baadbaan=/opt/update-toolbox/lab-versions/baadbaan.txt
```

در API (فقط Loopback با Bearer Token) مسیرهای `POST /v1/preflight` و `POST /v1/workflow/plan` وجود دارند. درخواست باید داخل `bundle_root` و `version_files` تأییدشده باشد. اجرا/آپدیت از API **فعال نیست**.

## تست‌های ضروری قبل از تحویل

۱. CI سبز Windows/Linux، `go test -count=1 ./...`، `go vet ./...`، `go test -race`، `gofmt`.  
۲. تست واقعی Docker Compose با دیتابیس و سرویس‌های ساختگیِ مشابه بادبان، نه مشتری؛ صحت dump و restore.  
۳. تست کنترل Downgrade از CLI و API با Bundle معتبر و نسخه‌های نامنطبق.  
۴. تست بازیابی فایل/SQL تحت خطا، قطع برق/SIGKILL، و ادامه پس از Crash بدون اجرای دوباره Migration.  
۵. اعتبارسنجی permission/ownership، storage bind mount یا named volume، disk space، backup retention، امضای بسته، مهاجرت خود Toolbox و مجوز دسترسی در مشتری.  
۶. اجرای دقیق V1 service updates با سناریوهای rollback و approval.

## صحبت کوتاه برای ارائه

> V2 را حول یک هسته مشترک Go طراحی کرده‌ایم؛ Cobra CLI و HTTP API از Preflight یکسان استفاده می‌کنند. JSON Config فرمان‌ها و ترتیب آن‌ها را تعریف می‌کند. Downgrade به‌صورت غیرقابل دورزدن رد می‌شود. در تست آزمایشگاهی SQL و storage/app از یک Snapshot بازیابی شده‌اند و وضعیت عملیات در Journal + Lock ثبت می‌شود. برای استقرار روی مشتری، اتصال Executor به عملیات واقعی Docker/Service، امضای بسته، بازیابی پایدار و تست End-to-End هنوز Gateهای الزامی هستند.

**فقط زمانی واژه «آماده استقرار» را استفاده کنیم که همه Gateها PASS شده باشند.**
