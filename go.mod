module github.com/pliu/projectbuilder

go 1.26

// npm packages sometimes ship Go files; keep them out of ./... patterns.
ignore ./web/node_modules

require github.com/google/uuid v1.6.0
