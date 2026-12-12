<div align="center">

# 🌐 NetBridge Pro

### موتور حرفه‌ای تانل و مدیریت ارتباط سرورها

**Secure • Native • Multiplexed**

![Version](https://img.shields.io/badge/Version-v.1.0.1-0891b2?style=for-the-badge)
![Linux](https://img.shields.io/badge/Platform-Linux-222222?style=for-the-badge)
![Go](https://img.shields.io/badge/Language-Go-00ADD8?style=for-the-badge)
![Status](https://img.shields.io/badge/Status-Pre--Release-orange?style=for-the-badge)

[English Documentation](README.en.md) |
[دانلود آخرین نسخه](https://github.com/saeeddr68/NetBridgePro/releases/tag/v.1.0.1)

</div>

---

## 🚀 نصب سریع

دستور زیر را با دسترسی root روی سرور لینوکس اجرا کنید.

```bash
bash <(curl -fsSL https://github.com/saeeddr68/NetBridgePro/releases/download/v.1.0.1/install.sh)
```

### روش پیشنهادی نصب همراه با بررسی صحت فایل

```bash
(
  set -e
  tmp="$(mktemp -d)"
  trap 'rm -rf -- "$tmp"' EXIT

  curl -fsSL \
    https://github.com/saeeddr68/NetBridgePro/releases/download/v.1.0.1/install.sh \
    -o "$tmp/install.sh"

  echo "5c181aba87f0e94384b4a8f91dc97477070363fdd8e594c17483d6401c8933c1  $tmp/install.sh" |
    sha256sum -c -

  bash "$tmp/install.sh"
)
```

دستور نصب برای هر دو سرور یکسان است.

برای نصب‌های موجود از منوی مدیریت یا به‌روزرسانی استفاده کنید.

## 📋 ورود به منوی مدیریت

```bash
netbridge menu
```

## 💎 معرفی پروژه

NetBridge Pro یک موتور مستقل تانل مبتنی بر زبان Go
به همراه پنل مدیریت خط فرمان است.

این پروژه برای ایجاد ارتباط رمزنگاری‌شده میان سرورهای
لینوکس و مدیریت انتقال ترافیک TCP طراحی شده است.

موتور تانل در برنامه مدیریت تعبیه شده است و برای
راه‌اندازی اولیه نیازی به دانلود جداگانه Core نیست.

## ⚡ امکانات

| قابلیت | توضیحات |
| --- | --- |
| Native Core | موتور مستقل مبتنی بر Go |
| Embedded Core | موتور تعبیه‌شده در برنامه مدیریت |
| TCP-TLS | ارتباط رمزنگاری‌شده |
| Multiplexing | انتقال چندین جریان روی ارتباط تانل |
| Secure Pairing | اتصال احراز هویت‌شده دو سرور |
| MultiPort | پشتیبانی از چندین مسیر انتقال |
| Port Management | افزودن، ویرایش و حذف پورت |
| Live Control | کانال مدیریت احراز هویت‌شده |
| Live Monitoring | مشاهده وضعیت و اتصالات تانل |
| Complete Uninstall | حذف منابع اختصاصی برنامه |
| Signed Releases | بررسی امضای دیجیتال انتشار |
| AMD64 / ARM64 | پشتیبانی از دو معماری لینوکس |

## 🔗 ساختار ارتباط

```mermaid
flowchart LR
    U[Users] --> I[Iran Server]
    I <-->|TCP-TLS MUX| F[Foreign Server]
    F --> S[Target Service]
```

## 🖥️ آموزش راه‌اندازی

### مرحله اول: سرور ایران

1. دستور نصب را اجرا کنید.
2. وارد منوی مدیریت شوید.
3. نقش Server را انتخاب کنید.
4. پورت تانل و پورت عمومی را مشخص کنید.
5. کلید اتصال Pairing Key را دریافت کنید.

### مرحله دوم: سرور خارج

1. همان دستور نصب را اجرا کنید.
2. وارد منوی مدیریت شوید.
3. نقش Client را انتخاب کنید.
4. کلید اتصال سرور ایران را وارد کنید.
5. پس از تکمیل نصب، وضعیت تانل را بررسی کنید.

کلید اتصال را در اختیار افراد دیگر قرار ندهید.

## 📦 پیش‌نیازها

| مورد | توضیحات |
| --- | --- |
| سیستم‌عامل | Linux |
| معماری | x86_64 / aarch64 |
| مدیریت سرویس | systemd |
| سطح دسترسی | root برای نصب |
| ابزارها | Bash, curl, OpenSSL, Python 3 |
| محیط آزمایش‌شده | Ubuntu x86_64 |

نسخه ARM64 ساخته شده است، اما تست عملیاتی روی
سخت‌افزار ARM64 هنوز تکمیل نشده است.

## 🛡️ امنیت

- رمزنگاری ارتباط تانل با TLS
- احراز هویت در فرآیند Pairing
- کانال مدیریت احراز هویت‌شده
- امضای دیجیتال Ed25519
- اعتبارسنجی فایل‌های انتشار با SHA256
- بررسی کلید عمومی ناشر

کلیدهای خصوصی، اطلاعات سرورها و تنظیمات عملیاتی
نباید در مخزن عمومی منتشر شوند.

## 📥 فایل‌های انتشار

| فایل | کاربرد |
| --- | --- |
| install.sh | نصب‌کننده |
| netbridge-linux-amd64 | برنامه مدیریت AMD64 |
| netbridge-linux-arm64 | برنامه مدیریت ARM64 |
| netbridge-core-linux-amd64 | موتور AMD64 |
| netbridge-core-linux-arm64 | موتور ARM64 |
| manifest.json | مشخصات و هش فایل‌ها |
| manifest.sig | امضای دیجیتال |

[مشاهده و دانلود فایل‌های نسخه v.1.0.1](https://github.com/saeeddr68/NetBridgePro/releases/tag/v.1.0.1)

## 🧪 وضعیت توسعه

نسخه v.1.0.1 یک نسخه آزمایشی عمومی است.

### بررسی‌های انجام‌شده

- ساخت نسخه AMD64 و ARM64
- تست‌های رگرسیون ویندوز
- اعتبارسنجی فایل‌های امضاشده
- نصب آزمایشی روی دو سرور لینوکس
- اتصال امن دو سرور
- آزمایش مدیریت پورت‌ها
- آزمایش حذف کامل برنامه
- دانلود عمومی نصب‌کننده و بررسی SHA256

### بررسی‌های باقی‌مانده

- اجرای کامل نصب‌کننده عمومی
- اجرای کامل تست‌های رگرسیون لینوکس
- تست عملیاتی ARM64
- اعتبارسنجی کامل انتقال ترافیک
- هماهنگ‌سازی شناسه نسخه Core با Manifest

## ⚖️ حقوق انتشار

Copyright © 2026 saeeddr68

حقوق مشارکت‌های اصلی متعلق به مالک پروژه است.
حقوق اشخاص ثالث و شرایط مجوزهای مربوط به آن‌ها
همچنان محفوظ است.

عمومی بودن مخزن به معنی اعطای مجوز متن‌باز نیست.

---

<div align="center">

### NetBridge Pro

Developed and maintained by **saeeddr68**

[GitHub](https://github.com/saeeddr68/NetBridgePro) |
[Releases](https://github.com/saeeddr68/NetBridgePro/releases)

</div>
