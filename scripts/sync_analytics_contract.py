"""Sync Core's private contract from an adjacent Analytics checkout."""

import argparse
import json
from pathlib import Path
import subprocess

import yaml


ROOT = Path(__file__).resolve().parents[1]
DEST = ROOT / "contracts" / "v1"
SPEC = "contracts/analytics.openapi.yaml"
FIXTURES = ("fixtures/request-analysis.json", "fixtures/response-analysis.json")
POST_PATHS = ("/internal/v1/analyze", "/internal/v1/assistant")


def synchronize(source: Path) -> dict[Path, str]:
    git = ["git", "-C", str(source), "-c", "core.commitGraph=false"]
    inputs = (SPEC, *FIXTURES)
    if subprocess.check_output(git + ["status", "--porcelain", "--", *inputs], text=True).strip():
        raise ValueError("El contrato o los ejemplos de Analytics tienen cambios locales.")
    revision = subprocess.check_output(git + ["rev-parse", "HEAD"], text=True).strip()
    spec = yaml.safe_load((source / SPEC).read_text(encoding="utf-8"))
    if spec["openapi"] != "3.1.0" or set(spec["paths"]) != {*POST_PATHS, "/healthz", "/readyz"}:
        raise ValueError("Cambió la superficie de Analytics. Revisa el contrato antes de sincronizar.")

    spec["x-analytics-source"] = {"repository": "refineryguard-analytics", "revision": revision}
    spec["servers"] = [{"url": "http://analytics:8001", "description": "Red privada de Compose"}]
    spec["components"]["securitySchemes"] = {"analyticsBearer": {"type": "http", "scheme": "bearer"}}
    detail = {
        "type": "object",
        "required": ["detail"],
        "properties": {"detail": {"type": "string"}},
    }
    spec["components"]["schemas"]["AnalyticsDetailError"] = detail
    detail_ref = {"$ref": "#/components/schemas/AnalyticsDetailError"}

    # The FastAPI dependency reads Authorization as an optional header, but enforces a
    # valid Bearer token. Describe that runtime behavior to Core consumers.
    for path in POST_PATHS:
        operation = spec["paths"][path]["post"]
        parameters = [
            item for item in operation.pop("parameters", [])
            if not (item.get("in") == "header" and item.get("name", "").lower() == "authorization")
        ]
        if parameters:
            operation["parameters"] = parameters
        operation["security"] = [{"analyticsBearer": []}]
        unauthorized = operation["responses"]["401"]
        unauthorized["headers"] = {"WWW-Authenticate": {"schema": {"type": "string", "const": "Bearer"}}}
        unauthorized["content"] = {"application/json": {"schema": detail_ref}}

    assistant = spec["paths"]["/internal/v1/assistant"]["post"]["responses"]
    assistant["200"]["headers"] = {"X-Assistant-Provider": {
        "description": "Proveedor utilizado para generar la respuesta, cuando Analytics reporta su origen.",
        "schema": {"type": "string", "enum": ["local", "gemini"]},
    }}
    validation = assistant["422"]["content"]["application/json"]
    validation["schema"] = {"oneOf": [validation["schema"], detail_ref]}
    assistant["503"]["content"] = {"application/json": {"schema": detail_ref}}

    for path, status in (("/healthz", "ok"), ("/readyz", "ready")):
        response = spec["paths"][path]["get"]["responses"]["200"]["content"]["application/json"]
        response["schema"] = {
            "type": "object",
            "required": ["status"],
            "properties": {"status": {"type": "string", "const": status}},
        }

    outputs = {DEST / "analytics.openapi.yaml": yaml.safe_dump(spec, allow_unicode=True, sort_keys=True)}
    for name in FIXTURES:
        text = (source / name).read_text(encoding="utf-8")
        json.loads(text)
        outputs[DEST / "fixtures" / "analytics" / Path(name).name] = text
    return outputs


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("analytics", type=Path, help="raíz del checkout local de Analytics")
    parser.add_argument("--check", action="store_true", help="compara sin escribir archivos")
    args = parser.parse_args()

    stale = False
    for path, content in synchronize(args.analytics.resolve()).items():
        if args.check:
            if not path.is_file() or path.read_text(encoding="utf-8") != content:
                print(f"Desactualizado: {path.relative_to(ROOT)}")
                stale = True
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content, encoding="utf-8", newline="\n")
    if args.check and not stale:
        print("El contrato y los ejemplos de Core coinciden con el checkout de Analytics.")
    return int(stale)


if __name__ == "__main__":
    raise SystemExit(main())
