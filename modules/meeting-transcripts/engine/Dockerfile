FROM python:3.12-slim
RUN pip install --no-cache-dir faster-whisper==1.2.1 requests
# The model is part of the image, so nothing is downloaded (and no audio or
# text goes anywhere) while the module is running.
RUN python -c "from faster_whisper import WhisperModel; WhisperModel('small.en', device='cpu', compute_type='int8', download_root='/models')" && chmod -R a+rX /models
ENV HF_HUB_OFFLINE=1
COPY server.py test_server.py /app/
WORKDIR /app
USER nobody
CMD ["python", "-u", "server.py"]
