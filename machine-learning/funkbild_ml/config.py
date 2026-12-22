"""Runtime configuration for funkbild-ml, matching immich-ml environment naming."""

from __future__ import annotations

from pathlib import Path

from pydantic import Field, field_validator
from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    """Service configuration loaded from environment variables."""

    model_config = SettingsConfigDict(
        env_prefix="",
        case_sensitive=False,
        extra="ignore",
    )

    machine_learning_workers: int = Field(default=1, ge=1)
    machine_learning_worker_timeout: int = Field(default=120, ge=1)
    machine_learning_host: str = "0.0.0.0"
    machine_learning_port: int = Field(default=3003, ge=1, le=65535)
    machine_learning_cache_folder: Path = Path("./cache")
    machine_learning_default_model: str = "elster-works/funkbild-game-classifier-v1"
    machine_learning_model_ttl: float = Field(default=300.0, ge=0.0)
    machine_learning_model_ttl_poll_s: float = Field(default=10.0, gt=0.0)
    machine_learning_request_threads: int = Field(default=4, ge=1)
    machine_learning_model_inter_op_threads: int = Field(default=1, ge=0)
    machine_learning_model_intra_op_threads: int = Field(default=2, ge=0)
    machine_learning_preload_model: str | None = None
    hf_hub_offline: bool = False

    @field_validator("machine_learning_preload_model", mode="before")
    @classmethod
    def _empty_str_to_none(cls, value: object) -> object:
        if isinstance(value, str):
            stripped = value.strip()
            return stripped if stripped else None
        return value
