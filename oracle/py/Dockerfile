# rashomon/py:1 = pinned python:3.12-slim + python-dotenv 1.2.4 (hash-checked wheel). See docs/PROTOCOL.md.
FROM python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016
COPY requirements.txt /tmp/requirements.txt
RUN pip install --no-cache-dir --disable-pip-version-check --require-hashes --no-deps --only-binary :all: -r /tmp/requirements.txt \
 && rm /tmp/requirements.txt \
 && python -c 'import importlib.metadata as m; assert m.version("python-dotenv") == "1.2.4"'
