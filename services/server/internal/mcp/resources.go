package mcp

import (
	"context"
	"os"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/toolregistry"
)

// Only explicitly reviewed, packaged skill content is MCP-readable. Manifests
// contain internal model policy and are never exposed as resources.
func (s *Service) addResources(server *sdk.Server, registry *toolregistry.ToolRegistry) bool {
	root := os.Getenv("WHIPPET_SKILLS_PATH")
	if root == "" {
		root = toolregistry.RepositoryFile("runtimes", "worker", "skills")
	}
	added := false
	for _, id := range []string{"catalog-reuse", "test-author", "acceptance-summary", "module-authoring", "usecase-planner", "workspace-author"} {
		manifest, _, files, err := author.LoadSkill(root, id, registry)
		if err != nil {
			return false
		}
		s.addResource(server, "whippet://skill/"+id+"/main", id, files.Main)
		added = true
		for _, ref := range manifest.References {
			if id != "catalog-reuse" && ref.ID != "external-mcp" && !(id == "module-authoring" && ref.ID == "harness") &&
				!(id == "test-author" && ref.ID == "custom-report") {
				continue
			}
			s.addResource(server, "whippet://skill/"+id+"/references/"+ref.ID, id+"/"+ref.ID, files.References[ref.ID])
		}
	}
	return added
}

func (s *Service) addResource(server *sdk.Server, uri, name, content string) {
	server.AddResource(&sdk.Resource{Name: name, URI: uri, MIMEType: "text/markdown", Size: int64(len(content))}, func(ctx context.Context, _ *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		if _, err := s.recheckAgent(ctx); err != nil {
			return nil, sdk.ResourceNotFoundError(uri)
		}
		return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: content}}}, nil
	})
}
