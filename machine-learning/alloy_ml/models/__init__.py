"""Model loaders and inference wrappers for alloy-ml."""

from alloy_ml.models.game_classifier import (
    GameClassifier,
    read_bundle_metadata,
    select_execution_providers,
)

__all__ = ["GameClassifier", "read_bundle_metadata", "select_execution_providers"]
