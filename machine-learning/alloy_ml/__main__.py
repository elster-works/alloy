"""Run the alloy-ml service with `python -m alloy_ml`."""

import logging

from gunicorn.app.base import BaseApplication

from alloy_ml.config import Settings


class Classifier(BaseApplication):
    def load_config(self) -> None:
        self.settings = Settings()
        host = self.settings.machine_learning_host
        if ":" in host:
            host = f"[{host}]"
        self.cfg.set("bind", f"{host}:{self.settings.machine_learning_port}")
        self.cfg.set("workers", self.settings.machine_learning_workers)
        self.cfg.set("timeout", self.settings.machine_learning_worker_timeout)
        self.cfg.set("worker_class", "uvicorn_worker.UvicornWorker")

    def load(self):
        # Import ONNX Runtime and create each worker's model cache after fork.
        from alloy_ml.main import create_app

        logging.basicConfig(level=logging.INFO)
        return create_app(self.settings)


def run() -> None:
    Classifier().run()


if __name__ == "__main__":
    run()
