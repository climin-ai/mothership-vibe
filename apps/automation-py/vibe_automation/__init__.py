"""Mothership Vibe Python automation sidecar.

Internal loopback-only FastAPI service called by the Go API sidecar
(docs/API.md §8.3). It owns scripting-shaped work (`/next` PLAN.md workflows
and future automations); it is a client of Go, never a peer (languages.md §4).
"""

__version__ = "0.1.0"
