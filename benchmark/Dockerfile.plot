FROM python:3.12-slim

WORKDIR /app
COPY benchmark/requirements.txt ./requirements.txt
RUN pip install --no-cache-dir -r requirements.txt

COPY benchmark/plot.py ./plot.py
ENV MPLCONFIGDIR=/tmp/matplotlib

ENTRYPOINT ["python3", "/app/plot.py"]
