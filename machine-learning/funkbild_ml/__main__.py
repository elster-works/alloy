"""Run the funkbild-ml service with `python -m funkbild_ml`."""

import logging

from gunicorn.app.base import BaseApplication

from funkbild_ml.config import Settings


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
        # Gunicorn 26+ enables a control socket under $HOME, which fails in
        # read-only sandboxes (DynamicUser + ProtectSystem=strict).
        if "control_socket_disable" in self.cfg.settings:
            self.cfg.set("control_socket_disable", True)

    def load(self):
        # Import ONNX Runtime and create each worker's model cache after fork.
        from funkbild_ml.main import create_app

        logging.basicConfig(level=logging.INFO)
        return create_app(self.settings)


def run() -> None:
    Classifier().run()


if __name__ == "__main__":
    run()
