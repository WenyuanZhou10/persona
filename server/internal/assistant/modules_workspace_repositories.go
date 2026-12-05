package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/modapi"
)

// workspaceRepositoryFailure preserves the original catalog error for the HTTP and tool adapters.
type workspaceRepositoryFailure struct{ error }

func (e workspaceRepositoryFailure) Unwrap() error { return e.error }

func (p workspaceConfigPort) Repositories(ctx context.Context) (modapi.WorkspaceRepositoryCatalog, error) {
	doc, err := p.s.repositoryDocument(ctx)
	if err != nil {
		return modapi.WorkspaceRepositoryCatalog{}, workspaceRepositoryFailure{err}
	}
	out := modapi.WorkspaceRepositoryCatalog{
		Manager: p.Manager(), CatalogRevision: doc.Revision,
		Repositories: make([]modapi.WorkspaceRepository, 0, len(doc.Repositories)),
	}
	for _, b := range doc.Repositories {
		out.Repositories = append(out.Repositories, workspaceRepository(b))
	}
	return out, nil
}

func (p workspaceConfigPort) Repository(ctx context.Context, id modapi.WorkspaceRepositoryID) (modapi.WorkspaceRepository, error) {
	return workspaceRepositoryResult(p.s.repositoryByID(ctx, string(id)))
}

func (p workspaceConfigPort) RepositoryProviders(ctx context.Context) []modapi.WorkspaceRepositoryProvider {
	return p.s.listRepositoryProviders(ctx)
}

func (p workspaceConfigPort) PreviewRepository(ctx context.Context, in modapi.WorkspaceRepositorySave) (modapi.WorkspaceRepository, error) {
	return workspaceRepositoryResult(p.s.repositorySaveBinding(withProviderBudget(ctx), repositorySaveRequestOf(in), "", false))
}

func (p workspaceConfigPort) SaveRepository(ctx context.Context, id modapi.WorkspaceRepositoryID, in modapi.WorkspaceRepositorySave) (modapi.WorkspaceRepository, error) {
	return workspaceRepositoryResult(p.s.saveRepositoryInput(ctx, string(id), repositorySaveRequestOf(in)))
}

func (p workspaceConfigPort) RemoveRepository(ctx context.Context, id modapi.WorkspaceRepositoryID) (string, error) {
	receipt, err := p.s.unbindRepository(ctx, string(id))
	if err != nil {
		return "", workspaceRepositoryFailure{err}
	}
	return receipt, nil
}

func (p workspaceConfigPort) RestoreRepository(ctx context.Context, id modapi.WorkspaceRepositoryID, receipt string) (modapi.WorkspaceRepository, error) {
	return workspaceRepositoryResult(p.s.restoreRepository(ctx, string(id), receipt))
}

func repositorySaveRequestOf(in modapi.WorkspaceRepositorySave) repositorySaveRequest {
	return repositorySaveRequest{repositoryInput: repositoryInput(in.WorkspaceRepositoryInput), SaveMode: in.SaveMode}
}

func workspaceRepositoryResult(b RepositoryBinding, err error) (modapi.WorkspaceRepository, error) {
	if err != nil {
		return modapi.WorkspaceRepository{}, workspaceRepositoryFailure{err}
	}
	return workspaceRepository(b), nil
}

func workspaceRepository(b RepositoryBinding) modapi.WorkspaceRepository {
	status := modapi.WorkspaceRepositoryUnverified
	if !b.VerifiedAt.IsZero() {
		status = modapi.WorkspaceRepositoryVerified
	}
	return modapi.WorkspaceRepository{
		Identity: b.Identity, ID: modapi.WorkspaceRepositoryID(b.ID), Name: b.Name, Aliases: b.Aliases,
		Purpose: b.Purpose, CloneURL: b.CloneURL, ProviderName: b.ProviderName, TaskWorkflow: b.TaskWorkflow,
		AgentCheckURL: b.AgentCheckURL, VerifiedAt: b.VerifiedAt, VerificationStatus: status,
	}
}
