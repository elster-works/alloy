# The game classifier service (machine-learning): FastAPI on ONNX
# Runtime, CPU only. No model is part of the package; at run time the service
# downloads one to MACHINE_LEARNING_CACHE_FOLDER or reads a bundle placed
# there by hand.
{
  lib,
  # pyproject.toml requires Python below 3.14, which is older than nixpkgs'
  # default python3.
  python313Packages,
  version ? (lib.importTOML ../machine-learning/pyproject.toml).project.version,
}:

let
  root = ../machine-learning;
  cleaned = lib.fileset.fromSource (import ./source.nix { inherit lib root; });
in
python313Packages.buildPythonApplication {
  pname = "alloy-ml";
  inherit version;
  pyproject = true;

  # README.md is the wheel's readme, so the build needs it.
  src = lib.fileset.toSource {
    inherit root;
    fileset = lib.fileset.intersection cleaned (
      lib.fileset.unions [
        (root + "/pyproject.toml")
        (root + "/README.md")
        (root + "/alloy_ml")
        (root + "/tests")
      ]
    );
  };

  build-system = [ python313Packages.hatchling ];

  dependencies =
    with python313Packages;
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
  nativeCheckInputs = with python313Packages; [
    httpx
    onnx
    pytestCheckHook
  ];

  pythonImportsCheck = [
    "alloy_ml.main"
    "alloy_ml.__main__"
    "uvicorn_worker"
  ];

  postInstall = ''
    install -Dm644 ${../LICENSE} "$out/share/doc/alloy-ml/LICENSE"
  '';

  meta = {
    description = "Open-source and self-hostable alternative to Medal.tv (game classifier)";
    homepage = "https://github.com/zekurio/alloy";
    license = lib.licenses.mit;
    mainProgram = "alloy-ml";
    platforms = [ "x86_64-linux" ];
  };
}
