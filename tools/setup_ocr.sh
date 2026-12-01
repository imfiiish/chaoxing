#!/usr/bin/env bash
# 安装可选的验证码自动识别环境：项目根目录下的 .venv + ddddocr。
# 需要 uv（https://docs.astral.sh/uv/）。
set -euo pipefail
cd "$(dirname "$0")/.."

PY_VERSION="${CX_OCR_PY_VERSION:-3.12}"

if ! command -v uv >/dev/null 2>&1; then
  echo "未找到 uv：请先安装 https://docs.astral.sh/uv/getting-started/installation/" >&2
  exit 1
fi

if [ ! -x .venv/bin/python ]; then
  echo "==> uv venv --python $PY_VERSION .venv"
  uv venv --python "$PY_VERSION" .venv
fi

echo "==> uv pip install ddddocr"
uv pip install --python .venv/bin/python "ddddocr>=1.5,<2"

echo "==> 检查识别器"
if .venv/bin/python tools/captcha_ocr.py --check; then
  echo "验证码自动识别已就绪：.venv（可用 CX_OCR=0 关闭）"
else
  echo "识别器自检失败，请检查上面的报错。" >&2
  exit 1
fi
