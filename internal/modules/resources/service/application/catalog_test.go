package application

import (
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/compose"
	deploymentcontroller "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/controller"
	deploymentstore "github.com/swarm-deploy/swarm-deploy/internal/modules/deployments/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/dispatcher"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/events"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/history"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/event/outbox"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/application/metadata/enrichment"
	"github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/domain"
	servicestore "github.com/swarm-deploy/swarm-deploy/internal/modules/resources/service/infrastructure/repository"
	"github.com/swarm-deploy/swarm-deploy/internal/storage"
	"github.com/swarm-deploy/swarm-deploy/internal/swarm"
	"go.uber.org/mock/gomock"
)

func TestCatalogProjectionAndChildEventAreAtomic(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
	publisher := dispatcher.NewMockDispatcher(ctrl)
	gomock.InOrder(
		publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.ServiceCatalogUpdated{})).
			Return(assert.AnError),
		publisher.EXPECT().Publish(gomock.Any(), gomock.AssignableToTypeOf(&events.ServiceCatalogUpdated{})).
			Return(nil),
	)
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "old", Stack: "app"}}))
	deploymentID := saveSuccessfulDeployment(t, db, "app", compose.File{})
	catalog := NewCatalog(store, deploymentstore.NewStore(db), db, publisher, &swarm.Swarm{}, enrichment.NewExtractor())

	event := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: deploymentID, StackName: "app",
	}}
	services := []domain.Info{{Name: "new", Stack: "app", Image: "new:1"}}
	require.ErrorIs(t, catalog.applyDeployment(t.Context(), "deploy-success", event, services), assert.AnError)
	_, oldExists, err := store.Find(t.Context(), "app", "old")
	require.NoError(t, err)
	assert.True(t, oldExists, "catalog replacement must roll back with child publication")
	var receipts int
	require.NoError(t, db.Get(t.Context(), &receipts, "SELECT count(*) FROM service_catalog_receipts"))
	assert.Zero(t, receipts, "receipt must roll back with catalog replacement")

	require.NoError(t, catalog.applyDeployment(t.Context(), "deploy-success", event, services))
	stored, exists, err := store.Find(t.Context(), "app", "new")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, "new:1", stored.Image)
	require.NoError(t, db.Get(t.Context(), &receipts, "SELECT count(*) FROM service_catalog_receipts"))
	assert.Equal(t, 1, receipts)
}

func TestCatalogStaleDeploymentDoesNotPersistReceiptOrCatalog(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "current", Stack: "app"}}))
	now := time.Date(2026, 4, 5, 6, 7, 8, 9, time.UTC)
	_, err = db.Exec(t.Context(), `INSERT INTO deployments
		(id,stack,"commit",status,error_code,phase,started_at,finished_at,
		 desired_payload,details_payload,changes_payload)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		"current-deployment", "app", "commit", "succeeded", "", "completed", now, now,
		`{}`, `{}`, `[]`)
	require.NoError(t, err)
	_, err = db.Exec(t.Context(),
		"INSERT INTO desired_snapshots(stack,deployment_id) VALUES (?,?)", "app", "current-deployment")
	require.NoError(t, err)
	catalog := NewCatalog(store, deploymentstore.NewStore(db), db, dispatcher.NewMockDispatcher(ctrl), &swarm.Swarm{}, enrichment.NewExtractor())
	stale := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: "stale-deployment", StackName: "app",
	}}

	require.NoError(t, catalog.applyDeployment(t.Context(), "stale-event", stale,
		[]domain.Info{{Name: "stale", Stack: "app"}}))
	_, currentExists, err := store.Find(t.Context(), "app", "current")
	require.NoError(t, err)
	assert.True(t, currentExists)
	var receipts int
	require.NoError(t, db.Get(t.Context(), &receipts, "SELECT count(*) FROM service_catalog_receipts"))
	assert.Zero(t, receipts)
}

func TestCatalogMissingBaselineSkipsProjection(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "current", Stack: "app"}}))
	catalog := NewCatalog(store, deploymentstore.NewStore(db), db, dispatcher.NewMockDispatcher(ctrl), &swarm.Swarm{}, enrichment.NewExtractor())
	event := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: "missing", StackName: "app",
	}}

	require.NoError(t, catalog.applyDeployment(t.Context(), "missing-event", event,
		[]domain.Info{{Name: "stale", Stack: "app"}}))
	_, currentExists, err := store.Find(t.Context(), "app", "current")
	require.NoError(t, err)
	assert.True(t, currentExists)
	var receipts int
	require.NoError(t, db.Get(t.Context(), &receipts, "SELECT count(*) FROM service_catalog_receipts"))
	assert.Zero(t, receipts)
}

func TestCatalogBaselineReadErrorIsReturned(t *testing.T) {
	ctrl := gomock.NewController(t)
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
	require.NoError(t, store.ReplaceStack(t.Context(), "app", []domain.Info{{Name: "current", Stack: "app"}}))
	deploymentDB := storage.NewMockDatabase(ctrl)
	deploymentDB.EXPECT().Dialect().Return(db.Dialect())
	deploymentDB.EXPECT().Get(gomock.Any(), gomock.Any(), gomock.Any(), "app").Return(assert.AnError)
	catalog := NewCatalog(store, deploymentstore.NewStore(deploymentDB), db, dispatcher.NewMockDispatcher(ctrl), &swarm.Swarm{}, enrichment.NewExtractor())
	event := &events.DeploySuccess{DeployEvent: events.DeployEvent{
		DeploymentID: "deployment", StackName: "app",
	}}

	err = catalog.applyDeployment(t.Context(), "deploy-success", event,
		[]domain.Info{{Name: "new", Stack: "app"}})
	require.ErrorIs(t, err, assert.AnError)
	_, currentExists, readErr := store.Find(t.Context(), "app", "current")
	require.NoError(t, readErr)
	assert.True(t, currentExists)
}

func saveSuccessfulDeployment(
	t *testing.T,
	db storage.Database,
	stack string,
	desired compose.File,
) string {
	t.Helper()
	lifecycle := deploymentcontroller.NewService(db, &dispatcher.NopDispatcher{})
	attempt, err := lifecycle.StartIfChanged(t.Context(), stack, "commit", desired, true, deploymentcontroller.StartOptions{TargetServices: desired.Compose.Services.Names()})
	require.NoError(t, err)
	require.NotNil(t, attempt)
	require.NoError(t, lifecycle.Complete(t.Context(), attempt.ID, deploymentcontroller.Completion{
		Outcome: deploymentcontroller.CompletionSucceeded,
	}))
	return attempt.DeploymentID
}

func TestCatalogOperationsRollbackDataAndOutboxOnFailure(t *testing.T) {
	for _, operation := range []string{"bootstrap", "deployment"} {
		for _, stage := range []string{"save", "publish"} {
			t.Run(operation+"/"+stage, func(t *testing.T) {
				db, err := storage.OpenSQLite(t.Context(), t.TempDir())
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, db.Close()) })
				store := servicestore.NewSQLStore(db)
				old := []domain.Info{{Stack: "app", Name: "old"}}
				_, err = store.ReplaceUnmanagedSnapshot(t.Context(), old)
				require.NoError(t, err)
				bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
				consumer, err := history.NewSQLStore(db, 100)
				require.NoError(t, err)
				require.NoError(t, bus.Subscribe(events.TypeNameServiceCatalogUpdated, "history", consumer))
				catalog := NewCatalog(store, deploymentstore.NewStore(db), db, bus, &swarm.Swarm{}, enrichment.NewExtractor())
				deploymentID := saveSuccessfulDeployment(t, db, "app", compose.File{})
				if stage == "save" {
					_, err = db.Exec(t.Context(), `CREATE TRIGGER fail_save BEFORE INSERT ON services
      WHEN NEW.name='broken' BEGIN SELECT RAISE(ABORT, 'save failed'); END`)
				} else {
					_, err = db.Exec(t.Context(), `CREATE TRIGGER fail_publish BEFORE INSERT ON outbox_deliveries
      BEGIN SELECT RAISE(ABORT, 'publish failed'); END`)
				}
				require.NoError(t, err)
				next := []domain.Info{{Stack: "app", Name: "first"}, {Stack: "app", Name: "broken"}}
				if operation == "bootstrap" {
					err = catalog.replaceUnmanagedSnapshot(t.Context(), next)
				} else {
					err = catalog.applyDeployment(t.Context(), "source", &events.DeploySuccess{
						DeployEvent: events.DeployEvent{StackName: "app", DeploymentID: deploymentID},
					}, next)
				}
				require.Error(t, err)
				all, err := store.ReadAll(t.Context())
				require.NoError(t, err)
				assert.Equal(t, old, all)
				for _, table := range []string{"outbox_events", "outbox_deliveries", "service_catalog_receipts"} {
					var count int
					query, _, buildErr := db.Dialect().From(table).Select(goqu.COUNT("*")).ToSQL()
					require.NoError(t, buildErr)
					require.NoError(t, db.Get(t.Context(), &count, query))
					assert.Zero(t, count)
				}
			})
		}
	}
}

func TestCatalogOperationsPublishOnlyActualChanges(t *testing.T) {
	db, err := storage.OpenSQLite(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store := servicestore.NewSQLStore(db)
	bus := dispatcher.NewOutboxDispatcher(outbox.New(db))
	consumer, err := history.NewSQLStore(db, 100)
	require.NoError(t, err)
	require.NoError(t, bus.Subscribe(events.TypeNameServiceCatalogUpdated, "history", consumer))
	catalog := NewCatalog(store, deploymentstore.NewStore(db), db, bus, &swarm.Swarm{}, enrichment.NewExtractor())
	snapshot := []domain.Info{{Stack: "app", Name: "api", Image: "api:1"}, {Stack: "app", Name: "neighbor"}}
	require.NoError(t, catalog.replaceUnmanagedSnapshot(t.Context(), snapshot))
	require.NoError(t, catalog.replaceUnmanagedSnapshot(t.Context(), snapshot))
	desired := compose.File{Compose: compose.Compose{Services: []compose.Service{{Name: "api", Image: "api:1"}}}}
	firstID := saveSuccessfulDeployment(t, db, "app", desired)
	deployment := &events.DeploySuccess{DeployEvent: events.DeployEvent{StackName: "app", DeploymentID: firstID}}
	require.NoError(t, catalog.applyDeployment(t.Context(), "first", deployment, snapshot[:1]))
	// A genuinely new DeploySuccess with identical catalog content must retain its receipt without an event.
	desired.Compose.Services[0].Image = "api:2"
	deployment.DeploymentID = saveSuccessfulDeployment(t, db, "app", desired)
	require.NoError(t, catalog.applyDeployment(t.Context(), "second", deployment, snapshot[:1]))
	// Same source with different data remains suppressed by its existing receipt.
	require.NoError(t, catalog.applyDeployment(t.Context(), "second", deployment, []domain.Info{{Name: "wrong"}}))
	require.NoError(t, catalog.replaceUnmanagedSnapshot(t.Context(), snapshot))
	var eventsCount, receipts int
	require.NoError(t, db.Get(t.Context(), &eventsCount, "SELECT count(*) FROM outbox_events WHERE event_type='ServiceCatalogUpdated'"))
	assert.Equal(t, 2, eventsCount, "one discovery and one adoption; unchanged operations publish nothing")
	require.NoError(t, db.Get(t.Context(), &receipts, "SELECT count(*) FROM service_catalog_receipts"))
	assert.Equal(t, 2, receipts)
	all, err := store.ReadAll(t.Context())
	require.NoError(t, err)
	snapshot[0].Managed = true
	assert.Equal(t, snapshot, all, "deployment preserves the external neighbor in the same stack")
}

func TestCatalogUnchangedLegacyPayloadDoesNotPublish(t *testing.T) {
	for _, operation := range []string{"bootstrap", "deployment"} {
		t.Run(operation, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			db, err := storage.OpenSQLite(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			store := servicestore.NewSQLStore(db)
			var owner any
			if operation == "deployment" {
				owner = "gitops"
			}
			_, err = db.Exec(t.Context(), "INSERT INTO services(stack,name,payload,managed_by) VALUES(?,?,?,?)",
				"app", "api", `{"spec":{"labels":{"b":"2","a":"1"}},"image":"api:1"}`, owner)
			require.NoError(t, err)
			catalog := NewCatalog(store, deploymentstore.NewStore(db), db, dispatcher.NewMockDispatcher(ctrl), &swarm.Swarm{}, enrichment.NewExtractor())
			snapshot := []domain.Info{{Stack: "app", Name: "api", Image: "api:1", Spec: swarm.ServiceSpec{Labels: map[string]string{"a": "1", "b": "2"}}}}
			if operation == "bootstrap" {
				require.NoError(t, catalog.replaceUnmanagedSnapshot(t.Context(), snapshot))
			} else {
				id := saveSuccessfulDeployment(t, db, "app", compose.File{})
				require.NoError(t, catalog.applyDeployment(t.Context(), "source", &events.DeploySuccess{
					DeployEvent: events.DeployEvent{StackName: "app", DeploymentID: id},
				}, snapshot))
				var receipts int
				require.NoError(t, db.Get(t.Context(), &receipts, "SELECT count(*) FROM service_catalog_receipts"))
				assert.Equal(t, 1, receipts)
			}
		})
	}
}

func TestStackReleaseProjection(t *testing.T) {
	for _, kind := range []events.Type{events.TypeStackDeleted, events.TypeStackUnmanaged} {
		t.Run(kind.String(), func(t *testing.T) {
			ctx := t.Context()
			db, err := storage.OpenSQLite(ctx, t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			store := servicestore.NewSQLStore(db)
			require.NoError(t, store.ReplaceStack(ctx, "app", []domain.Info{{Stack: "app", Name: "api"}, {Stack: "app", Name: "removed"}}))
			ctrl := gomock.NewController(t)
			services := swarm.NewMockServiceManager(ctrl)
			if kind == events.TypeStackUnmanaged {
				filter := swarm.ListServicesFilter{Stack: "app"}
				services.EXPECT().ListServices(gomock.Any(), filter).Return(nil, assert.AnError)
				services.EXPECT().ListServices(gomock.Any(), filter).
					Return([]swarm.StackService{{Name: "api", Stack: "app"}}, nil).AnyTimes()
			}
			publisher := dispatcher.NewMockDispatcher(ctrl)
			publisher.EXPECT().Publish(gomock.Any(), &events.ServiceCatalogUpdated{StackName: "app"}).Return(nil)
			catalog := NewCatalog(store, deploymentstore.NewStore(db), db, publisher, &swarm.Swarm{Services: services}, nil)
			d := &events.StackDeletion{Kind: kind, RequestID: "request", StackName: "app"}
			envelope := events.Envelope{ID: "release", OccurredAt: time.Now().UTC(), Event: d}
			if kind == events.TypeStackUnmanaged {
				require.ErrorIs(t, catalog.ReleaseStack(ctx, envelope, d), assert.AnError)
			}
			require.NoError(t, catalog.ReleaseStack(ctx, envelope, d))
			require.NoError(t, catalog.ReleaseStack(ctx, envelope, d))
			rows, err := store.ReadByStack(ctx, "app")
			require.NoError(t, err)
			if kind == events.TypeStackUnmanaged {
				require.Len(t, rows, 1)
				require.Equal(t, "api", rows[0].Name)
				require.False(t, rows[0].Managed)
			} else {
				require.Empty(t, rows)
			}
		})
	}
}
