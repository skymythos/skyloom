package project

import "context"

type Repository interface {
	Create(context.Context, Project) error
	Get(context.Context, string) (Project, error)
	List(context.Context, string) ([]Project, error)
}
