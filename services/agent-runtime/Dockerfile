FROM python:3.11-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1

WORKDIR /app

RUN groupadd --system app && useradd --system --gid app --create-home app

COPY requirements.lock ./
RUN pip install -r requirements.lock

COPY runtime ./runtime
COPY agents ./agents
COPY tools ./tools
COPY sessions ./sessions

RUN chown -R app:app /app
USER app

EXPOSE 8081

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD python -c "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8081/health/live', timeout=3)"

CMD ["uvicorn", "runtime.server:app", "--host", "0.0.0.0", "--port", "8081"]
