#!/usr/bin/env python3
"""识别超星风控验证码（4 位字母 / 数字）。

由 Go 服务端调用：图片从标准输入传入，标准输出只打印一行 JSON。

    .venv/bin/python tools/captcha_ocr.py < captcha.png
    .venv/bin/python tools/captcha_ocr.py captcha.png
    .venv/bin/python tools/captcha_ocr.py --check

输出：
    成功  {"code": "ab12"}
    失败  {"error": "..."}
"""

import argparse
import json
import sys

# 超星验证码只会出现这 62 个字符；限制范围能明显减少 ddddocr 的误识别。
DEFAULT_CHARSET = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"


def emit(payload, code=0):
    json.dump(payload, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")
    sys.stdout.flush()
    return code


def fail(message):
    return emit({"error": message}, 1)


def main():
    parser = argparse.ArgumentParser(description="Chaoxing captcha OCR helper")
    parser.add_argument("path", nargs="?", help="图片路径，省略时从 stdin 读取")
    parser.add_argument("--check", action="store_true", help="只检查 ddddocr 是否可用")
    parser.add_argument("--charset", default=DEFAULT_CHARSET, help="限制识别字符集")
    args = parser.parse_args()

    try:
        import ddddocr
    except Exception as exc:  # noqa: BLE001 - 任何导入失败都按“未安装”处理
        return fail(
            "未安装 ddddocr，请先运行 tools/setup_ocr.sh"
            "（uv venv + uv pip install ddddocr）：%s" % exc
        )

    if args.check:
        return emit({"ok": True, "ddddocr": getattr(ddddocr, "__version__", "unknown")})

    if args.path:
        try:
            with open(args.path, "rb") as fh:
                data = fh.read()
        except OSError as exc:
            return fail("读取验证码图片失败：%s" % exc)
    else:
        data = sys.stdin.buffer.read()

    if not data:
        return fail("验证码图片为空")

    try:
        ocr = ddddocr.DdddOcr(show_ad=False)
        ocr.set_ranges(args.charset)
        code = (ocr.classification(data) or "").strip()
    except Exception as exc:  # noqa: BLE001 - 模型异常统一上报
        return fail("验证码识别失败：%s" % exc)

    if not code:
        return fail("验证码识别失败：没有识别出字符")
    return emit({"code": code})


if __name__ == "__main__":
    sys.exit(main())
