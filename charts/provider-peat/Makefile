HELM ?= helm

# values to override
IMAGE_PREFIX ?= ghcr.io/openeverest
PROVIDER_IMAGE_NAME ?= provider-peat
VERSION ?= 0.1.0
CHART_VERSION ?= $(VERSION)

.PHONY: prepare-chart
prepare-chart:
	# appVersion, the provider release, comes from the tagged commit
	# (`make bump`): generate stamped the Provider's release.version with it.
	yq eval -i '.version = "$(CHART_VERSION)"' Chart.yaml
	yq eval -i '.image.repository = "$(IMAGE_PREFIX)/$(PROVIDER_IMAGE_NAME)"' values.yaml
	yq eval -i '.image.tag = "$(VERSION)"' values.yaml
	$(MAKE) deps

.PHONY: release
release: prepare-chart

.PHONY: deps
deps:
	$(HELM) version
	# PEAT is installed separately because it owns a cluster-wide Platform.
