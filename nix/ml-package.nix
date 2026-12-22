# The game classifier service (machine-learning): FastAPI on ONNX
# Runtime, CPU only. No model is part of the package; at run time the service
# downloads one to MACHINE_LEARNING_CACHE_FOLDER or reads a bundle placed
# there by hand.
{
  lib,
  python3Packages,
  version ? (lib.importTOML ../machine-learning/pyproject.toml).project.version,
}:

let
  root = ../machine-learning;
  cleaned = lib.fileset.fromSource (import ./source.nix { inherit lib root; });
in
python3Packages.buildPythonApplication {
  pname = "funkbild-ml";
  inherit version;
  pyproject = true;

  # README.md is the wheel's readme, so the build needs it.
  src = lib.fileset.toSource {
    inherit root;
    fileset = lib.fileset.intersection cleaned (
      lib.fileset.unions [
        (root + "/pyproject.toml")
        (root + "/README.md")
        (root + "/funkbild_ml")
        (root + "/tests")
      ]
    );
  };

  build-system = [ python3Packages.hatchling ];

  dependencies =
    with python3Packages;
    [
      fastapi
      huggingface-hub
      gunicorn
      uvicorn-worker
      numpy
      onnxruntime
      pillow
      pydantic
      pydantic-settings
      python-multipart
      uvicorn
    ]
    ++ uvicorn.optional-dependencies.standard;

  # The tests build their own small ONNX bundle and need no network.
  nativeCheckInputs = with python3Packages; [
    httpx
    onnx
    pytestCheckHook
  ];

  pythonImportsCheck = [
    "funkbild_ml.main"
    "funkbild_ml.__main__"
    "uvicorn_worker"
  ];

  postInstall = ''
    install -Dm644 ${../LICENSE} "$out/share/doc/funkbild-ml/LICENSE"
  '';

  meta = {
    description = "Open-source and self-hostable alternative to Medal.tv (game classifier)";
    homepage = "https://github.com/elster-works/funkbild";
    license = lib.licenses.mit;
    mainProgram = "funkbild-ml";
    platforms = [ "x86_64-linux" ];
  };
}
