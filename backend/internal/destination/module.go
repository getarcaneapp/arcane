package destination

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/middleware"
	"getarcane.dev/arcane/v3/pkg/authz"
	"getarcane.dev/arcane/v3/pkg/handlerutil"
)

type (
	Module struct {
		service                *RemoteDestinationService
		syncRemoteDestinations func(context.Context)
	}
)

func New(service *RemoteDestinationService, syncRemoteDestinations func(context.Context)) *Module {
	return &Module{service: service, syncRemoteDestinations: syncRemoteDestinations}
}

func (m *Module) Service() *RemoteDestinationService {
	if m == nil {
		return nil
	}
	return m.service
}

func (m *Module) RegisterRoutes(api huma.API) {
	if m == nil {
		RegisterRemoteDestinations(api, nil, nil)
		return
	}
	RegisterRemoteDestinations(api, m.service, m.syncRemoteDestinations)
}

func RegisterRemoteDestinations(api huma.API, service *RemoteDestinationService, syncRemoteDestinations func(context.Context)) {
	handler := &remoteDestinationHandler{service: service, syncRemoteDestinations: syncRemoteDestinations}

	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"list-s3-destinations",
			http.MethodGet,
			remoteDestinationPath,
			"List remote destinations",
			"List saved backup destinations with search, sorting, and pagination",
			remoteDestinationTag,
		),
		authz.PermS3DestinationsList, handler.list)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"list-all-s3-destinations",
			http.MethodGet,
			remoteDestinationPath+"/options",
			"List all remote destination options",
			"List saved remote destinations for backup configuration selectors",
			remoteDestinationTag,
		),
		authz.PermS3DestinationsList, handler.listAll)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"sync-s3-destinations",
			http.MethodPost,
			remoteDestinationPath+"/sync",
			"Sync remote destinations",
			"Synchronize manager-owned remote destinations to an agent",
			remoteDestinationTag,
		),
		authz.PermS3DestinationsSync, handler.sync)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation("get-s3-destination", http.MethodGet, remoteDestinationPath+"/{id}", "Get remote destination", "", remoteDestinationTag),
		authz.PermS3DestinationsRead, handler.get)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation("create-s3-destination", http.MethodPost, remoteDestinationPath, "Create remote destination", "", remoteDestinationTag),
		authz.PermS3DestinationsCreate, handler.create)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation("update-s3-destination", http.MethodPatch, remoteDestinationPath+"/{id}", "Update remote destination", "", remoteDestinationTag),
		authz.PermS3DestinationsUpdate, handler.update)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"test-s3-destination-configuration",
			http.MethodPost,
			remoteDestinationPath+"/test",
			"Test unsaved remote destination configuration",
			"Verify upload, download, and delete access before saving a remote destination",
			remoteDestinationTag,
		),
		authz.PermS3DestinationsTest, handler.testConfiguration)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"authorize-s3-destination",
			http.MethodPost,
			remoteDestinationPath+"/authorize",
			"Sign in to Google Drive",
			"Start a Google sign-in and return the code to enter on the Google page, or finish it with the returned device code and get the secret for the destination",
			remoteDestinationTag,
		),
		authz.PermS3DestinationsTest, handler.authorize)
	middleware.RegisterWithActionPermissions(api,
		huma.Operation{
			OperationID: "s3-destination-action",
			Method:      http.MethodPost,
			Path:        remoteDestinationPath + "/{id}",
			Summary:     "Test remote destination",
			Description: "Verify upload, download, and delete access using the saved or supplied remote destination configuration",
			Tags:        []string{remoteDestinationTag},
			Security:    handlerutil.DefaultOperationSecurity(),
		},
		"action",
		map[string]string{
			"test": authz.PermS3DestinationsTest,
		},
		handler.test)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation(
			"get-s3-destination-usage",
			http.MethodGet,
			remoteDestinationPath+"/{id}/usage",
			"Check remote destination references",
			"Report whether backup records, policies, or settings on this environment still reference the destination",
			remoteDestinationTag,
		),
		authz.PermS3DestinationsRead, handler.inUse)
	handlerutil.RegisterSecured(api,
		handlerutil.Operation("delete-s3-destination", http.MethodDelete, remoteDestinationPath+"/{id}", "Delete remote destination", "", remoteDestinationTag),
		authz.PermS3DestinationsDelete, handler.delete)
}
