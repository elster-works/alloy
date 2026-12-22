"""Model loaders and inference wrappers for funkbild-ml."""

from funkbild_ml.models.game_classifier import (
    GameClassifier,
    read_bundle_metadata,
    select_execution_providers,
)

__all__ = ["GameClassifier", "read_bundle_metadata", "select_execution_providers"]
