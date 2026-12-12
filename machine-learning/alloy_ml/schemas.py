"""Pydantic schemas for model bundles and HTTP request/response payloads."""

from __future__ import annotations

from typing import Literal

from pydantic import BaseModel, ConfigDict, Field


class ModelConfig(BaseModel):
    """Contract for `model_config.json` inside a model cache directory."""

    model_config = ConfigDict(extra="ignore")

    schema_version: int = 1
    model_name: str
    architecture: str = "unknown"
    input_size: tuple[int, int]
    resize_mode: Literal["direct", "letterbox"] = "direct"
    interpolation: Literal["bicubic", "bilinear"] = "bicubic"
    mean: tuple[float, float, float] = (0.485, 0.456, 0.406)
    std: tuple[float, float, float] = (0.229, 0.224, 0.225)
    temperature: float = Field(default=1.0, gt=0.0)
    confidence_threshold: float = Field(default=0.35, ge=0.0, le=1.0)
    ood_energy_threshold: float = -5.0
    num_classes: int = Field(ge=1)
    embedding_dim: int | None = Field(default=None, ge=1)
    trained_at: str | None = None
    metrics: dict[str, float] | None = None


class LabelEntry(BaseModel):
    """Single class label in `labels.json`."""

    model_config = ConfigDict(extra="ignore")

    index: int = Field(ge=0)
    slug: str
    name: str
    steam_appid: int | None = None
    aliases: list[str] = Field(default_factory=list)


class LabelsFile(BaseModel):
    """Contract for `labels.json` inside a model cache directory."""

    model_config = ConfigDict(extra="ignore")

    schema_version: int = 1
    labels: list[LabelEntry]


class ClassificationOptions(BaseModel):
    """Per-request inference options for game classification."""

    model_config = ConfigDict(extra="forbid")

    topK: int = Field(default=5, ge=1, le=50)
    minScore: float = Field(default=0.05, ge=0.0, le=1.0)
    returnEmbedding: bool = False


class DetectionEntry(BaseModel):
    """Model selection and options for the detection sub-task."""

    model_config = ConfigDict(extra="forbid")

    modelName: str | None = None
    options: ClassificationOptions = Field(default_factory=ClassificationOptions)


class GameClassificationTask(BaseModel):
    """Game classification task entry inside `entries` JSON."""

    model_config = ConfigDict(extra="forbid")

    detection: DetectionEntry = Field(default_factory=DetectionEntry)


class PredictEntries(BaseModel):
    """Top-level `entries` JSON payload modeled on immich-ml."""

    model_config = ConfigDict(populate_by_name=True, extra="forbid")

    game_classification: GameClassificationTask | None = Field(
        default=None,
        alias="game-classification",
    )


class InfoResponse(BaseModel):
    """Response payload for `GET /info`."""

    status: Literal["ok"] = "ok"
    version: str
    defaultModel: str
    loadedModels: list[str]
    availableProviders: list[str]
    cacheFolder: str


class PrepareRequest(BaseModel):
    """Request body of `POST /models/prepare`."""

    model_config = ConfigDict(extra="forbid")

    modelName: str | None = None


class PreparedModelConfig(BaseModel):
    """The part of a bundle's `model_config.json` that `POST /models/prepare` reports."""

    modelName: str
    numClasses: int
    trainedAt: str | None
    architecture: str


class PrepareResponse(BaseModel):
    """Response payload for `POST /models/prepare`."""

    version: str
    modelName: str
    state: Literal["loaded", "cached", "downloading", "failed"]
    error: str | None
    config: PreparedModelConfig | None
