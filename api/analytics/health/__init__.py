"""/health (process up) and /ready (kafka: every consumer for this pool running; pubsub: the publisher is up)."""

from fastapi import APIRouter, Request
from fastapi.responses import JSONResponse

router = APIRouter()


@router.get("/health")
def health() -> dict:
    return {"status": "healthy"}


@router.get("/ready")
def ready(request: Request) -> JSONResponse:
    # Set by the lifespan once the bus is up; absent while it is still starting.
    is_ready = getattr(request.app.state, "ready", None)
    if is_ready is not None and is_ready():
        return JSONResponse({"status": "ready"})
    return JSONResponse({"status": "not_ready"}, status_code=503)
