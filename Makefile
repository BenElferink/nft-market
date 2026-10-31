PYTHON ?= python3

.PHONY: help test-render-tools
help:
	@echo 'test-render-tools: validate the offline Render generator and entrypoint'
	@echo 'Release and database qualification: docs/render-runtime.md'

test-render-tools:
	$(PYTHON) -m unittest discover -s scripts -p 'test_render_blueprint.py'
	sh -n deploy/render/entrypoint.sh
	$(PYTHON) -m py_compile scripts/qualify-render-baseline.py
