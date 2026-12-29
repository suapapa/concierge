.PHONY: all build push lint swagger sqlc sqlc-vet migrate-status migrate-up migrate-down

TAG=latest
CR=icn.vultrcr.com/homincr1
IMAGE_TAG=${CR}/concierge:${TAG} 

all: lint push

build:
	docker buildx build --platform linux/amd64 -t ${IMAGE_TAG} .

push: swagger build
	docker push ${IMAGE_TAG}

lint:
	golangci-lint run ./...

swagger:
	@which swag > /dev/null || (echo "swag not found. Install with: go install github.com/swaggo/swag/cmd/swag@latest" && exit 1)
	swag init -g main.go -o docs --parseInternal

sqlc:
	@which sqlc > /dev/null || (echo "sqlc not found. Install with: brew install sqlc" && exit 1)
	sqlc generate

sqlc-vet:
	@which sqlc > /dev/null || (echo "sqlc not found. Install with: brew install sqlc" && exit 1)
	sqlc vet

migrate-status:
	@which goose > /dev/null || (echo "goose not found. Install with: brew install goose" && exit 1)
	goose -dir internal/store/migrations postgres "$${CONCIERGE_DATABASE_URL}" status

migrate-up:
	@which goose > /dev/null || (echo "goose not found. Install with: brew install goose" && exit 1)
	goose -dir internal/store/migrations postgres "$${CONCIERGE_DATABASE_URL}" up

migrate-down:
	@which goose > /dev/null || (echo "goose not found. Install with: brew install goose" && exit 1)
	goose -dir internal/store/migrations postgres "$${CONCIERGE_DATABASE_URL}" down
