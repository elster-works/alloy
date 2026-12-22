# syntax=docker/dockerfile:1

FROM ghcr.io/astral-sh/uv:python3.12-bookworm-slim AS builder

ENV UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    UV_PYTHON_DOWNLOADS=never

WORKDIR /app

COPY pyproject.toml uv.lock README.md ./
COPY funkbild_ml ./funkbild_ml

RUN uv sync --frozen --no-dev

FROM python:3.12-slim-bookworm AS runtime

ENV PATH="/app/.venv/bin:$PATH" \
    PYTHONUNBUFFERED=1 \
    MACHINE_LEARNING_HOST="0.0.0.0" \
    MACHINE_LEARNING_PORT="3003" \
    MACHINE_LEARNING_CACHE_FOLDER="/cache" \
    HF_HOME="/cache/huggingface"

RUN useradd --system --uid 10001 --create-home --shell /usr/sbin/nologin funkbild \
    && mkdir -p /cache \
    && chown funkbild:funkbild /cache

WORKDIR /app

COPY --from=builder --chown=funkbild:funkbild /app/.venv /app/.venv
COPY --from=builder --chown=funkbild:funkbild /app/funkbild_ml /app/funkbild_ml

USER funkbild

VOLUME ["/cache"]
EXPOSE 3003

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD python -c "import os, urllib.request; port = os.environ.get('MACHINE_LEARNING_PORT', '3003'); urllib.request.urlopen(f'http://127.0.0.1:{port}/ping', timeout=3)"

CMD ["python", "-m", "funkbild_ml"]
