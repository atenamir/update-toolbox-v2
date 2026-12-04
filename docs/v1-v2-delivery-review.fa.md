# گزارش تطبیق Update Toolbox V1 و V2

مرجع V1: آرشیو اصلی update-toolbox-go-main، شامل api/handler.go، cmd/server/server.go، scripts/update/update.go، scripts/generator/generator.go، scripts/backup و scripts/restore و ماژول‌های پنج سرویس. این گزارش تغییرات اصلی و جزئی قابل ردیابی را دسته‌بندی می‌کند؛ فهرست خط‌به‌خط همه commitها یا تأیید عملیاتی Production نیست.

## معماری و اجرای CLI/API

| موضوع | محل در V1 | محل در V2 و دلیل تغییر |
|---|---|---|
| Entry point | main.go، cmd/root.go | main.go، cmd/root.go؛ Factory Function برای ساخت command مستقل و انتقال error به main |
| خروجی و Exit Code | cmd و logger | cmd/root.go، main.go؛ SilenceErrors/SilenceUsage برای جلوگیری از خطای تکراری |
| تنظیمات | config/config.go، update-toolbox.yaml | internal/runtimeconfig/config.go، command_env.go، executable.go؛ JSON/ENV، دستور و آرگومان مجزا، حذف وابستگی به مسیر مشتری |
| CLI و API | cmd/patch/generate.go، api/handler.go | cmd/patch.go، cmd/workflow.go، internal/application؛ هسته مشترک و جلوگیری از تکرار اعتبارسنجی |
| HTTP server | cmd/server/server.go، api/server.go | cmd/serve.go، internal/api/handler.go؛ پورت 9990 قابل تغییر، توکن جداگانه Read/Mutation، graceful shutdown |
| قرارداد Update UI | api/handler.go: patchHandle/stateHandle | internal/api/platform.go، internal/application/platform_receipt.go؛ POST /patch و GET /state با وضعیت filename-keyed و operation ID، پذیرش بعد از snapshot خصوصی |
| Progress | pkg/loading، pkg/db/packageStore.go | internal/orchestrator/progress.go، internal/engine/engine.go، cmd/staging_update.go، internal/application/operations.go؛ درصد مراحل ثبت‌شده، JSON و stderr جدا |
| خطای نسخه | منطق نسخه و release history پراکنده | internal/version/version.go، internal/patch/preflight.go، internal/api/handler.go؛ ErrDowngrade، ErrSameVersion و source mismatch؛ کدهای قابل ترجمه UI |
| توقف | api/handler.go: stopHandle | internal/api/handler.go، internal/workflow/process_linux.go؛ درخواست cancellation، نه ادعای پایان قطعی writer |
| مسیرهای API | api/handler.go | internal/api/scope.go و scope_snapshot.go؛ ریشه مجاز، snapshot از handle، جلوگیری از دسترسی به مسیر دلخواه |
| وظایف موازی | scripts/update/update.go | internal/orchestrator/plan.go، v1_parity.go، internal/engine/engine.go؛ ترتیب کنترل‌شده مراحل، maintenance و snapshot هماهنگ؛ کاهش خطر رقابت بین کامپوننت‌ها |

## Package generation و ایمنی پچ

| موضوع | محل V1 | محل V2 و دلیل |
|---|---|---|
| Release history | types/package.go، scripts/generator/generator.go | internal/patch/manifest.go؛ انتخاب دو release آخر و اعتبارسنجی همه نسخه‌های کامپوننت |
| Git diff | utils/git.go، internal/*/generate.go | internal/patch/git.go، component_diff.go، component_repos.go؛ resolve tag به commit ثابت و بررسی ancestry، A/M/D بدون checkout |
| چند کامپوننت | scripts/generator، internal/baadbaan، technical، docker، toolbox، discovery | internal/patch/components.go، component_archive.go، bundle.go؛ حفظ پنج کامپوننت، فقط اجزای تغییرکرده |
| Linux target | وابسته به دستورات و مسیر host | internal/runtimeconfig/target.go، linux.go، config.go، internal/patch/bundle_target_check.go، cmd/bundle.go؛ OS/arch/family/distro، هدف Linux برای پچ مشتری |
| اعتبارسنجی مسیر | utils/tar.go، utils/package.go | internal/patch/protected_paths.go، path_transition.go، archive.go، verify.go؛ رد traversal، مسیر protected، symlink و تغییر ناسازگار path |
| سلامت فایل | utils/tar.go، بسته‌بندی | internal/patch/hash.go، builder.go، archive_stream.go؛ SHA256، bounded stream، فایل ناقص یا اضافه رد شود |
| امضای Artifact | utils/encrypt.go، کلید ثابت config/config.go | internal/patch/signature.go، sealed_bundle.go، cmd/bundle_signature.go؛ Ed25519 دامنه‌دار روی SHA256، کلید خصوصی فقط release builder؛ بسته تک‌فایلی امضاشده؛ معادل رمزگذاری قدیمی نیست |
| فرمت Manifest | package.json و فایل‌های هر سرویس | internal/patch/manifest.go، bundle.go، builder.go؛ source/target digest، mode و metadata |
| Composer | internal/baadbaan/generate.go، internal/technical/generate.go، utils/php.go | internal/patch/composer_guard.go، composer_transition.go، vendor_artifact.go، cmd/vendor.go؛ dependency tree آماده و امضاشده، بررسی composer.json/lock و diff vendor؛ سازگاری واقعی PHP و vendor خاص همچنان شرط پذیرش |
| حفاظت local drift | عملیات Git و فایل V1 | internal/patch/apply.go، recover.go، protected_paths.go، ownership.go؛ بررسی source hash/mode قبل از mutation و حفظ فایل‌های protected؛ adapter زنده باید این قواعد را رعایت کند |
| Patch publication | generator و tar | internal/patch/safe_archive.go، bundle.go، sealed_bundle.go؛ فایل موقت، verification، انتشار بدون overwrite |

## Backup، Update و Recovery

| موضوع | محل V1 | محل V2 و دلیل |
|---|---|---|
| ترتیب مراحل Baadbaan و Technical | internal/baadbaan/update.go، internal/technical/update.go | internal/orchestrator/v1_parity.go، v1_coverage.go؛ حفظ ترتیب مجوز، backup، config clear، apply، autoload، migration، view/config cache، restart |
| Docker و Discovery | internal/docker/update.go، internal/discovery/update.go | internal/orchestrator/v1_parity.go، internal/application/staging_update.go؛ Docker down بعد از گروه و dependency impact graph |
| قفل عملیات | وظایف goroutine و state قبلی | internal/orchestrator/lock.go، lock_owner_linux.go، journal.go؛ عملیات همزمان رد می‌شود، lock قدیمی بدون بررسی پاک نمی‌شود |
| State persistence | pkg/db/db.go، pkg/db/packageStore.go | internal/orchestrator/state.go، journal.go، history.go؛ journal اتمیک و history جدا از state جاری، اجرای شکست‌خورده موفق بازنویسی نمی‌شود |
| Backup فایل پچ | internal/*/backup.go و utils/git.go | internal/patch/backup.go، backup_integrity.go، backup_snapshot.go؛ hash، اندازه، mode و ownership؛ مسیر آزمایشگاهی /tmp از durable backup جداست |
| Backup دیتابیس | utils/db.go، scripts/backup، internal/*/backup.go | internal/dbbackup/dump.go، native.go، inventory.go، import.go؛ dump قابل بررسی، routines/events/triggers، fingerprint schema، ورودی SQL تأییدشده |
| Storage snapshot | internal/baadbaan/backup.go، technical/backup.go | internal/servicebackup/service.go، durable.go، storage_metadata_linux.go، restore.go؛ snapshot مقید به operation و source version، checksum و completion marker |
| Rollback | scripts/rollback/rollback.go و internal/*/rollback.go | internal/application/staging_update.go، staging_recovery.go، internal/patch/recover.go؛ reverse compensation، توقف در شکست، عدم restore مخرب پس از release |
| Health check | restart در workflowهای V1 | internal/application/staging_update.go، forward_recovery.go؛ internal health، version verification، public probe در صورت پیکربندی و forward reconciliation |
| Retention | backup و فایل‌های موقت | internal/application/prune.go، cmd/operation.go؛ dry run، حفاظت عملیات فعال/حل‌نشده و metadata snapshot پایدار |
| Organization | api/handler.go، backupOrganizationHandle/restore | internal/organization/catalog.go، snapshot.go، cascade.go، scope.go، internal/application/organization.go، internal/api/organization.go، cmd/organization.go؛ 110 جدول schema فعلی، SQL پارامتری، transaction، snapshot پیش از restore، کلید یکتا و keyless، کنترل scope/cascade؛ shared rows و triggers پرریسک همچنان fail-closed |
| Self-update | internal/toolbox/update.go، scripts/update/update.go (restart TODO) | internal/selfupdate/release.go، install_linux.go، activate.go، pending.go، cmd/self_update.go؛ signed binary، atomic replacement، حفظ predecessor، Supervisor hooks، recovery و downgrade guard |
| مدیریت فرآیند | utils/commands.go، pkg/suppervisor | internal/workflow/workflow.go، process_linux.go؛ timeout، argv مجزا، process group و وضعیت termination نامطمئن |
| تست‌ها | بررسی‌های دستی/کد V1 | internal/*/*_test.go، .github/workflows/go-safety.yml، e2e-fixture.yml، laravel-fixture.yml، security-audit.yml، linux-families.yml؛ unit، race، Linux/Windows build، MariaDB/Composer fixture، Linux family smoke |

## قرارداد پلتفرم

- default API: 127.0.0.1:9990؛ TOOLBOX_API_LISTEN و --listen. برای ارتباط کانتینر بادبان از TLS reverse proxy یا مسیر شبکه تأییدشده استفاده شود.
- ساخت customer artifact: patch bundle-create و سپس patch bundle-seal؛ فایل .utbx شامل همان bundle و signature است.
- UI: فایل را در bundle_root مجاز منتشر کند و POST /patch?version=filename.utbx با mutation token ارسال کند. GET /state?version=filename.utbx با read token درصد و وضعیت را می‌خواند.
- پچ تکراری already_current و پچ قدیمی downgrade_forbidden. هیچ کدام مجوز mutation نمی‌دهند.
- فایل .enc رمزگذاری‌شده V1 و GET mutation بدون توکن عمداً پشتیبانی نشده‌اند؛ Laravel/frontend واقعی باید با قرارداد جدید تطبیق داده شود.
- تمام hookهای workflow از ENV JSON یا JSON قابل تغییرند؛ safety flagهای داخلی Git/MariaDB ثابت و به‌صورت آرگومان کنترل‌شده باقی مانده‌اند.

## محدودیت پذیرش

کد و fixtureها معادل محیط واقعی محصول نیستند. Adapterهای واقعی پنج کامپوننت، PHP/Composer و vendor، سیاست بازگردانی آبجکت‌های اضافی DB، shared/trigger ownership، Full Organization Restore، backup retention اجرایی و آزمون‌های واقعی reboot/self-update/rollback هنوز نیاز به تأیید دارند. Execution gate حالت staging عمداً حفظ شده است. این گزارش مجوز نصب روی مشتری یا ادعای production-ready نیست. نتایج CI باید برای SHA نهایی از GitHub Actions خوانده شوند.
