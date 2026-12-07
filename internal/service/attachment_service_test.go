package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"task-manager-api/internal/repository"
	"task-manager-api/internal/worker"
	"task-manager-api/pkg/metrics"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockStorageClient struct {
	uploadFunc          func(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error
	downloadFunc        func(ctx context.Context, key string) (io.ReadCloser, error)
	deleteFunc          func(ctx context.Context, key string) error
	getPresignedURLFunc func(ctx context.Context, key string, expiry time.Duration) (string, error)
	ensureBucketFunc    func(ctx context.Context) error
}

func (m *mockStorageClient) Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error {
	if m.uploadFunc != nil {
		return m.uploadFunc(ctx, key, reader, size, contentType)
	}
	return nil
}

func (m *mockStorageClient) Download(ctx context.Context, key string) (io.ReadCloser, error) {
	if m.downloadFunc != nil {
		return m.downloadFunc(ctx, key)
	}
	return io.NopCloser(bytes.NewReader([]byte("mock content"))), nil
}

func (m *mockStorageClient) Delete(ctx context.Context, key string) error {
	if m.deleteFunc != nil {
		return m.deleteFunc(ctx, key)
	}
	return nil
}

func (m *mockStorageClient) GetPresignedURL(ctx context.Context, key string, expiry time.Duration) (string, error) {
	if m.getPresignedURLFunc != nil {
		return m.getPresignedURLFunc(ctx, key, expiry)
	}
	return "https://storage.local/presigned-url", nil
}

func (m *mockStorageClient) EnsureBucket(ctx context.Context) error {
	if m.ensureBucketFunc != nil {
		return m.ensureBucketFunc(ctx)
	}
	return nil
}

type mockTaskDistributor struct {
	distributeDeleteStorageObjectFn func(ctx context.Context, payload worker.DeleteStorageObjectPayload, opts ...asynq.Option) error
}

func (m *mockTaskDistributor) DistributeCleanupExpiredTokens(context.Context, ...asynq.Option) error {
	return nil
}

func (m *mockTaskDistributor) DistributeCleanupExpiredIdempotencyKeys(context.Context, ...asynq.Option) error {
	return nil
}

func (m *mockTaskDistributor) DistributeScanDueTasks(context.Context, ...asynq.Option) error {
	return nil
}

func (m *mockTaskDistributor) DistributeDeadlineReminder(context.Context, worker.DeadlineReminderPayload, ...asynq.Option) error {
	return nil
}

func (m *mockTaskDistributor) DistributeSendWebhook(context.Context, worker.SendWebhookPayload, ...asynq.Option) error {
	return nil
}

func (m *mockTaskDistributor) DistributeDeleteStorageObject(ctx context.Context, payload worker.DeleteStorageObjectPayload, opts ...asynq.Option) error {
	if m.distributeDeleteStorageObjectFn != nil {
		return m.distributeDeleteStorageObjectFn(ctx, payload, opts...)
	}
	return nil
}

func (m *mockTaskDistributor) Close() error { return nil }

type mockAttachmentQuerier struct {
	mockQuerier
	getTaskByIDFn                    func(ctx context.Context, id uuid.UUID) (repository.Task, error)
	getProjectByIDFn                 func(ctx context.Context, id uuid.UUID) (repository.Project, error)
	getProjectMemberFn               func(ctx context.Context, arg repository.GetProjectMemberParams) (repository.ProjectMember, error)
	createTaskAttachmentFn           func(ctx context.Context, arg repository.CreateTaskAttachmentParams) (repository.TaskAttachment, error)
	getTaskAttachmentByIDFn          func(ctx context.Context, id uuid.UUID) (repository.TaskAttachment, error)
	listTaskAttachmentsByTaskIDFn    func(ctx context.Context, id uuid.UUID) ([]repository.TaskAttachment, error)
	deleteTaskAttachmentFn           func(ctx context.Context, arg repository.DeleteTaskAttachmentParams) error
	countAttachmentsByTaskIDFn       func(ctx context.Context, taskID uuid.UUID) (int64, error)
	getTotalAttachmentSizeByUserIDFn func(ctx context.Context, userID uuid.UUID) (int64, error)
	lockTaskAttachmentUploadFn       func(ctx context.Context, key int64) error
}

func (m *mockAttachmentQuerier) LockTaskAttachmentUpload(ctx context.Context, key int64) error {
	if m.lockTaskAttachmentUploadFn != nil {
		return m.lockTaskAttachmentUploadFn(ctx, key)
	}
	return nil
}

type mockAttachmentStore struct {
	*mockAttachmentQuerier
	withTxFn func(ctx context.Context, fn func(q repository.Querier) error) error
}

func (m *mockAttachmentStore) WithTx(ctx context.Context, fn func(q repository.Querier) error) error {
	if m.withTxFn != nil {
		return m.withTxFn(ctx, fn)
	}
	return fn(m.mockAttachmentQuerier)
}

func (m *mockAttachmentQuerier) GetTaskByID(ctx context.Context, id uuid.UUID) (repository.Task, error) {
	if m.getTaskByIDFn != nil {
		return m.getTaskByIDFn(ctx, id)
	}
	return repository.Task{}, pgx.ErrNoRows
}

func (m *mockAttachmentQuerier) GetProjectByID(ctx context.Context, id uuid.UUID) (repository.Project, error) {
	if m.getProjectByIDFn != nil {
		return m.getProjectByIDFn(ctx, id)
	}
	return repository.Project{}, pgx.ErrNoRows
}

func (m *mockAttachmentQuerier) GetProjectMember(ctx context.Context, arg repository.GetProjectMemberParams) (repository.ProjectMember, error) {
	if m.getProjectMemberFn != nil {
		return m.getProjectMemberFn(ctx, arg)
	}
	return repository.ProjectMember{}, pgx.ErrNoRows
}

func (m *mockAttachmentQuerier) CreateTaskAttachment(ctx context.Context, arg repository.CreateTaskAttachmentParams) (repository.TaskAttachment, error) {
	if m.createTaskAttachmentFn != nil {
		return m.createTaskAttachmentFn(ctx, arg)
	}
	return repository.TaskAttachment{}, nil
}

func (m *mockAttachmentQuerier) GetTaskAttachmentByID(ctx context.Context, id uuid.UUID) (repository.TaskAttachment, error) {
	if m.getTaskAttachmentByIDFn != nil {
		return m.getTaskAttachmentByIDFn(ctx, id)
	}
	return repository.TaskAttachment{}, pgx.ErrNoRows
}

func (m *mockAttachmentQuerier) ListTaskAttachmentsByTaskID(ctx context.Context, id uuid.UUID) ([]repository.TaskAttachment, error) {
	if m.listTaskAttachmentsByTaskIDFn != nil {
		return m.listTaskAttachmentsByTaskIDFn(ctx, id)
	}
	return nil, nil
}

func (m *mockAttachmentQuerier) DeleteTaskAttachment(ctx context.Context, arg repository.DeleteTaskAttachmentParams) error {
	if m.deleteTaskAttachmentFn != nil {
		return m.deleteTaskAttachmentFn(ctx, arg)
	}
	return nil
}

func (m *mockAttachmentQuerier) CountAttachmentsByTaskID(ctx context.Context, taskID uuid.UUID) (int64, error) {
	if m.countAttachmentsByTaskIDFn != nil {
		return m.countAttachmentsByTaskIDFn(ctx, taskID)
	}
	return 0, nil
}

func (m *mockAttachmentQuerier) GetTotalAttachmentSizeByUserID(ctx context.Context, userID uuid.UUID) (int64, error) {
	if m.getTotalAttachmentSizeByUserIDFn != nil {
		return m.getTotalAttachmentSizeByUserIDFn(ctx, userID)
	}
	return 0, nil
}

func TestAttachmentService_UploadAttachment(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	creatorID := uuid.New()
	viewerID := uuid.New()
	projectID := uuid.New()

	task := repository.Task{
		ID:        taskID,
		CreatorID: creatorID,
		ProjectID: pgtype.UUID{Bytes: projectID, Valid: true},
	}
	project := repository.Project{
		ID:      projectID,
		OwnerID: creatorID,
	}

	t.Run("Success", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, id uuid.UUID) (repository.Task, error) {
				if id == taskID {
					return task, nil
				}
				return repository.Task{}, pgx.ErrNoRows
			},
			getProjectByIDFn: func(_ context.Context, id uuid.UUID) (repository.Project, error) {
				if id == projectID {
					return project, nil
				}
				return repository.Project{}, pgx.ErrNoRows
			},
			createTaskAttachmentFn: func(_ context.Context, arg repository.CreateTaskAttachmentParams) (repository.TaskAttachment, error) {
				return repository.TaskAttachment{
					ID:          uuid.New(),
					TaskID:      arg.TaskID,
					UserID:      arg.UserID,
					FileName:    arg.FileName,
					FileSize:    arg.FileSize,
					ContentType: arg.ContentType,
					StorageKey:  arg.StorageKey,
					CreatedAt:   pgtype.Timestamptz{Time: time.Now(), Valid: true},
				}, nil
			},
		}
		mockStore := &mockStorageClient{}
		svc := NewAttachmentService(newFakeStore(mockRepo), mockStore, 10)

		resp, err := svc.UploadAttachment(ctx, creatorID, taskID, "report.pdf", 1024, "application/pdf", strings.NewReader("%PDF-1.4\n"+strings.Repeat("a", 1015)))
		require.NoError(t, err)
		assert.Equal(t, "report.pdf", resp.FileName)
		assert.Equal(t, int64(1024), resp.FileSize)
		assert.Equal(t, "application/pdf", resp.ContentType)
	})

	t.Run("EmptyFile", func(t *testing.T) {
		svc := NewAttachmentService(&mockAttachmentQuerier{}, &mockStorageClient{}, 10)
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "file.txt", 0, "text/plain", strings.NewReader(""))
		assert.ErrorIs(t, err, ErrEmptyFile)
	})

	t.Run("FileTooLarge", func(t *testing.T) {
		svc := NewAttachmentService(&mockAttachmentQuerier{}, &mockStorageClient{}, 1) // 1MB max
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "large.zip", 2*1024*1024, "application/zip", strings.NewReader("PK\x03\x04too big"))
		assert.ErrorIs(t, err, ErrFileTooLarge)
	})

	t.Run("DisallowedFileType_NotInAllowlist", func(t *testing.T) {
		svc := NewAttachmentService(&mockAttachmentQuerier{}, &mockStorageClient{}, 10)
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "malware.exe", 500, "application/octet-stream", strings.NewReader("bad"))
		assert.ErrorIs(t, err, ErrInvalidFileType)
	})

	t.Run("SpoofedExtension_HTMLInPDF", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "contract.pdf", 50, "application/pdf", strings.NewReader("<html><script>alert(1)</script></html>"))
		assert.ErrorIs(t, err, ErrInvalidFileType)
	})

	t.Run("SpoofedExtension_HTMLInPNG", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "photo.png", 50, "image/png", strings.NewReader("<html><body>malicious</body></html>"))
		assert.ErrorIs(t, err, ErrInvalidFileType)
	})

	t.Run("TaskNotFound_AntiIDOR", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return repository.Task{}, pgx.ErrNoRows
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		_, err := svc.UploadAttachment(ctx, creatorID, uuid.New(), "doc.pdf", 100, "application/pdf", strings.NewReader("%PDF-1.4 content"))
		assert.ErrorIs(t, err, ErrTaskNotFound)
	})

	t.Run("Forbidden_ViewerCannotUpload", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
			getProjectMemberFn: func(_ context.Context, arg repository.GetProjectMemberParams) (repository.ProjectMember, error) {
				if arg.UserID == viewerID {
					return repository.ProjectMember{Role: "viewer"}, nil
				}
				return repository.ProjectMember{}, pgx.ErrNoRows
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		_, err := svc.UploadAttachment(ctx, viewerID, taskID, "doc.pdf", 100, "application/pdf", strings.NewReader("%PDF-1.4 content"))
		assert.ErrorIs(t, err, ErrInsufficientProjectRole)
	})

	t.Run("QuotaExceeded_MaxAttachmentsPerTask", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
			getProjectMemberFn: func(_ context.Context, _ repository.GetProjectMemberParams) (repository.ProjectMember, error) {
				return repository.ProjectMember{Role: "editor"}, nil
			},
			countAttachmentsByTaskIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return 3, nil
			},
			getTotalAttachmentSizeByUserIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return 100, nil
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10, 3, 500)
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "doc.pdf", 100, "application/pdf", strings.NewReader("%PDF-1.4 content"))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAttachmentQuotaExceeded)
		assert.Contains(t, err.Error(), "maximum attachment limit of 3 files per task reached")
	})

	t.Run("QuotaExceeded_MaxUserStorageMB", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
			getProjectMemberFn: func(_ context.Context, _ repository.GetProjectMemberParams) (repository.ProjectMember, error) {
				return repository.ProjectMember{Role: "editor"}, nil
			},
			countAttachmentsByTaskIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return 1, nil
			},
			getTotalAttachmentSizeByUserIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return 4900 * 1024, nil
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10, 20, 5)
		fileBytes := make([]byte, 300*1024)
		copy(fileBytes, "%PDF-1.4 content")
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "doc.pdf", int64(len(fileBytes)), "application/pdf", bytes.NewReader(fileBytes))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAttachmentQuotaExceeded)
		assert.Contains(t, err.Error(), "user storage quota of 5 MB exceeded")
	})
}

func TestAttachmentService_ListAttachments(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	userID := uuid.New()

	t.Run("Success", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return repository.Task{ID: taskID, CreatorID: userID}, nil
			},
			listTaskAttachmentsByTaskIDFn: func(_ context.Context, id uuid.UUID) ([]repository.TaskAttachment, error) {
				assert.Equal(t, taskID, id)
				return []repository.TaskAttachment{
					{
						ID:          uuid.New(),
						TaskID:      taskID,
						UserID:      userID,
						FileName:    "spec.pdf",
						FileSize:    2048,
						ContentType: "application/pdf",
						CreatedAt:   pgtype.Timestamptz{Time: time.Now(), Valid: true},
					},
				}, nil
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		attachments, err := svc.ListAttachments(ctx, userID, taskID)
		require.NoError(t, err)
		assert.Len(t, attachments, 1)
		assert.Equal(t, "spec.pdf", attachments[0].FileName)
	})

	t.Run("TaskNotFound_AntiIDOR", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return repository.Task{}, pgx.ErrNoRows
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		_, err := svc.ListAttachments(ctx, userID, taskID)
		assert.ErrorIs(t, err, ErrTaskNotFound)
	})
}

func TestAttachmentService_GetAttachment(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	userID := uuid.New()
	attachmentID := uuid.New()

	t.Run("Success", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return repository.Task{ID: taskID, CreatorID: userID}, nil
			},
			getTaskAttachmentByIDFn: func(_ context.Context, id uuid.UUID) (repository.TaskAttachment, error) {
				if id == attachmentID {
					return repository.TaskAttachment{
						ID:          attachmentID,
						TaskID:      taskID,
						UserID:      userID,
						FileName:    "image.png",
						FileSize:    4096,
						ContentType: "image/png",
						StorageKey:  "tasks/" + taskID.String() + "/image.png",
						CreatedAt:   pgtype.Timestamptz{Time: time.Now(), Valid: true},
					}, nil
				}
				return repository.TaskAttachment{}, pgx.ErrNoRows
			},
		}
		mockStore := &mockStorageClient{
			downloadFunc: func(_ context.Context, _ string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("png binary stream")), nil
			},
		}
		svc := NewAttachmentService(mockRepo, mockStore, 10)

		att, stream, err := svc.GetAttachment(ctx, userID, taskID, attachmentID)
		require.NoError(t, err)
		defer stream.Close()

		assert.Equal(t, "image.png", att.FileName)
		content, _ := io.ReadAll(stream)
		assert.Equal(t, "png binary stream", string(content))
	})

	t.Run("AttachmentNotFound", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return repository.Task{ID: taskID, CreatorID: userID}, nil
			},
			getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
				return repository.TaskAttachment{}, pgx.ErrNoRows
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		_, _, err := svc.GetAttachment(ctx, userID, taskID, attachmentID)
		assert.ErrorIs(t, err, ErrAttachmentNotFound)
	})
}

func TestAttachmentService_DeleteAttachment(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	creatorID := uuid.New()
	uploaderID := uuid.New()
	otherUserID := uuid.New()
	attachmentID := uuid.New()

	task := repository.Task{
		ID:        taskID,
		CreatorID: creatorID,
	}
	attachment := repository.TaskAttachment{
		ID:         attachmentID,
		TaskID:     taskID,
		UserID:     uploaderID,
		StorageKey: "tasks/" + taskID.String() + "/file.pdf",
	}

	t.Run("AuthorDeletes_Success", func(t *testing.T) {
		deletedStorageKey := ""
		deletedDBID := uuid.Nil

		taskWithAssignee := task
		taskWithAssignee.AssigneeID = pgtype.UUID{Bytes: uploaderID, Valid: true}

		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return taskWithAssignee, nil
			},
			getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
				return attachment, nil
			},
			deleteTaskAttachmentFn: func(_ context.Context, arg repository.DeleteTaskAttachmentParams) error {
				deletedDBID = arg.ID
				assert.Equal(t, taskID, arg.TaskID)
				return nil
			},
		}
		mockStore := &mockStorageClient{
			deleteFunc: func(_ context.Context, key string) error {
				deletedStorageKey = key
				return nil
			},
		}
		svc := NewAttachmentService(mockRepo, mockStore, 10)

		err := svc.DeleteAttachment(ctx, uploaderID, taskID, attachmentID)
		require.NoError(t, err)
		assert.Equal(t, attachmentID, deletedDBID)
		assert.Equal(t, attachment.StorageKey, deletedStorageKey)
	})

	t.Run("EnqueuesOrphanCleanupWhenStorageDeleteFails", func(t *testing.T) {
		taskWithAssignee := task
		taskWithAssignee.AssigneeID = pgtype.UUID{Bytes: uploaderID, Valid: true}
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return taskWithAssignee, nil
			},
			getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
				return attachment, nil
			},
			deleteTaskAttachmentFn: func(_ context.Context, _ repository.DeleteTaskAttachmentParams) error {
				return nil
			},
		}
		mockStore := &mockStorageClient{
			deleteFunc: func(_ context.Context, _ string) error {
				return errors.New("temporary minio 500 internal error")
			},
		}
		var enqueuedKey string
		mockDist := &mockTaskDistributor{
			distributeDeleteStorageObjectFn: func(_ context.Context, payload worker.DeleteStorageObjectPayload, _ ...asynq.Option) error {
				enqueuedKey = payload.StorageKey
				return nil
			},
		}

		svc := NewAttachmentService(mockRepo, mockStore, 10)
		if d, ok := svc.(interface{ SetTaskDistributor(worker.TaskDistributor) }); ok {
			d.SetTaskDistributor(mockDist)
		}

		err := svc.DeleteAttachment(ctx, uploaderID, taskID, attachmentID)
		require.NoError(t, err)
		assert.Equal(t, attachment.StorageKey, enqueuedKey)
	})

	t.Run("StorageDeleteFails_EnqueueAlsoFails_LogsAndIncrementsMetric", func(t *testing.T) {
		taskWithAssignee := task
		taskWithAssignee.AssigneeID = pgtype.UUID{Bytes: uploaderID, Valid: true}
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return taskWithAssignee, nil
			},
			getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
				return attachment, nil
			},
			deleteTaskAttachmentFn: func(_ context.Context, _ repository.DeleteTaskAttachmentParams) error {
				return nil
			},
		}
		mockStore := &mockStorageClient{
			deleteFunc: func(_ context.Context, _ string) error {
				return errors.New("temporary minio 500 internal error")
			},
		}
		mockDist := &mockTaskDistributor{
			distributeDeleteStorageObjectFn: func(_ context.Context, _ worker.DeleteStorageObjectPayload, _ ...asynq.Option) error {
				return errors.New("redis-queue unavailable")
			},
		}

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		appMetrics := metrics.NewMetrics()

		svc := NewAttachmentService(mockRepo, mockStore, 10)
		if d, ok := svc.(interface{ SetTaskDistributor(worker.TaskDistributor) }); ok {
			d.SetTaskDistributor(mockDist)
		}
		if l, ok := svc.(interface{ SetLogger(*slog.Logger) }); ok {
			l.SetLogger(logger)
		}
		if m, ok := svc.(interface{ SetMetrics(*metrics.Metrics) }); ok {
			m.SetMetrics(appMetrics)
		}

		err := svc.DeleteAttachment(ctx, uploaderID, taskID, attachmentID)
		require.NoError(t, err)

		assert.Equal(t, float64(1), testutil.ToFloat64(appMetrics.StorageDeleteEnqueueFailures))
		logOut := logBuf.String()
		assert.Contains(t, logOut, "Failed to enqueue asynchronous storage object deletion")
		assert.Contains(t, logOut, "attachment_service.cleanup")
		assert.Contains(t, logOut, attachment.StorageKey)
		assert.Contains(t, logOut, "redis-queue unavailable")

		// Verify user_service source also logs contextual attributes and increments the metric
		enqueueStorageDelete(ctx, mockDist, logger, appMetrics, "user_service.delete_account", "tasks/user-key.txt", "user_id", uploaderID.String())
		assert.Equal(t, float64(2), testutil.ToFloat64(appMetrics.StorageDeleteEnqueueFailures))
		assert.Contains(t, logBuf.String(), "user_service.delete_account")
		assert.Contains(t, logBuf.String(), uploaderID.String())
	})

	t.Run("TaskCreatorModerates_Success", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
				return attachment, nil
			},
			deleteTaskAttachmentFn: func(_ context.Context, arg repository.DeleteTaskAttachmentParams) error {
				assert.Equal(t, taskID, arg.TaskID)
				assert.Equal(t, attachmentID, arg.ID)
				return nil
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		err := svc.DeleteAttachment(ctx, creatorID, taskID, attachmentID)
		require.NoError(t, err)
	})

	t.Run("Forbidden_RandomUser", func(t *testing.T) {
		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				// Give user access via AssigneeID so they can view task, but are neither author nor creator
				t := task
				t.AssigneeID = pgtype.UUID{Bytes: otherUserID, Valid: true}
				return t, nil
			},
			getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
				return attachment, nil
			},
		}
		svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
		err := svc.DeleteAttachment(ctx, otherUserID, taskID, attachmentID)
		assert.ErrorIs(t, err, ErrForbidden)
	})
}

func TestAttachmentService_ADR018_ViewerCreatorCannotModerate(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	creatorID := uuid.New()
	ownerID := uuid.New()
	projectID := uuid.New()
	otherUserID := uuid.New()
	attachmentID := uuid.New()

	task := repository.Task{
		ID:        taskID,
		CreatorID: creatorID,
		ProjectID: pgtype.UUID{Bytes: projectID, Valid: true},
	}
	project := repository.Project{
		ID:      projectID,
		OwnerID: ownerID,
	}
	attachment := repository.TaskAttachment{
		ID:         attachmentID,
		TaskID:     taskID,
		UserID:     otherUserID, // Uploaded by another user
		StorageKey: "tasks/" + taskID.String() + "/spec.pdf",
	}

	mockRepo := &mockAttachmentQuerier{
		getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
			return task, nil
		},
		getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
			return project, nil
		},
		getProjectMemberFn: func(_ context.Context, arg repository.GetProjectMemberParams) (repository.ProjectMember, error) {
			// Creator is merely a viewer in this project workspace
			if arg.UserID == creatorID {
				return repository.ProjectMember{ProjectID: projectID, UserID: creatorID, Role: "viewer"}, nil
			}
			return repository.ProjectMember{}, pgx.ErrNoRows
		},
		getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
			return attachment, nil
		},
	}

	svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)

	// Creator who is demoted to viewer cannot delete another member's attachment
	err := svc.DeleteAttachment(ctx, creatorID, taskID, attachmentID)
	require.ErrorIs(t, err, ErrInsufficientProjectRole)
}

func TestAttachmentService_ADR018_RemovedCreatorBlockedReadAndWrite(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	removedCreatorID := uuid.New()
	ownerID := uuid.New()
	projectID := uuid.New()
	attachmentID := uuid.New()

	task := repository.Task{
		ID:        taskID,
		CreatorID: removedCreatorID,
		ProjectID: pgtype.UUID{Bytes: projectID, Valid: true},
	}
	project := repository.Project{
		ID:      projectID,
		OwnerID: ownerID,
	}
	attachment := repository.TaskAttachment{
		ID:         attachmentID,
		TaskID:     taskID,
		UserID:     removedCreatorID,
		StorageKey: "tasks/" + taskID.String() + "/old.pdf",
	}

	// Creator is no longer in project_members
	mockRepo := &mockAttachmentQuerier{
		getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
			return task, nil
		},
		getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
			return project, nil
		},
		getProjectMemberFn: func(_ context.Context, _ repository.GetProjectMemberParams) (repository.ProjectMember, error) {
			return repository.ProjectMember{}, pgx.ErrNoRows // Removed!
		},
		getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
			return attachment, nil
		},
	}

	svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)

	t.Run("ListAttachments_Returns404", func(t *testing.T) {
		_, err := svc.ListAttachments(ctx, removedCreatorID, taskID)
		require.ErrorIs(t, err, ErrTaskNotFound)
	})

	t.Run("GetAttachment_Returns404", func(t *testing.T) {
		_, _, err := svc.GetAttachment(ctx, removedCreatorID, taskID, attachmentID)
		require.ErrorIs(t, err, ErrTaskNotFound)
	})

	t.Run("GetAttachmentPresignedURL_Returns404", func(t *testing.T) {
		_, err := svc.GetAttachmentPresignedURL(ctx, removedCreatorID, taskID, attachmentID, 0)
		require.ErrorIs(t, err, ErrTaskNotFound)
	})

	t.Run("UploadAttachment_Returns404", func(t *testing.T) {
		validPDF := "%PDF-1.4 sample content"
		_, err := svc.UploadAttachment(ctx, removedCreatorID, taskID, "file.pdf", int64(len(validPDF)), "application/pdf", strings.NewReader(validPDF))
		require.ErrorIs(t, err, ErrTaskNotFound)
	})

	t.Run("DeleteAttachment_Returns404", func(t *testing.T) {
		err := svc.DeleteAttachment(ctx, removedCreatorID, taskID, attachmentID)
		require.ErrorIs(t, err, ErrTaskNotFound)
	})
}

func TestAttachmentService_ADR018_EditorCannotModerate(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	editorID := uuid.New()
	ownerID := uuid.New()
	uploaderID := uuid.New()
	projectID := uuid.New()
	attachmentID := uuid.New()

	task := repository.Task{
		ID:        taskID,
		CreatorID: ownerID,
		ProjectID: pgtype.UUID{Bytes: projectID, Valid: true},
	}
	project := repository.Project{
		ID:      projectID,
		OwnerID: ownerID,
	}
	attachment := repository.TaskAttachment{
		ID:         attachmentID,
		TaskID:     taskID,
		UserID:     uploaderID,
		StorageKey: "tasks/" + taskID.String() + "/doc.pdf",
	}

	mockRepo := &mockAttachmentQuerier{
		getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
			return task, nil
		},
		getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
			return project, nil
		},
		getProjectMemberFn: func(_ context.Context, arg repository.GetProjectMemberParams) (repository.ProjectMember, error) {
			if arg.UserID == editorID {
				return repository.ProjectMember{ProjectID: projectID, UserID: editorID, Role: "editor"}, nil
			}
			return repository.ProjectMember{}, pgx.ErrNoRows
		},
		getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
			return attachment, nil
		},
	}

	svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)
	err := svc.DeleteAttachment(ctx, editorID, taskID, attachmentID)
	require.ErrorIs(t, err, ErrInsufficientProjectRole)
}

func TestAttachmentService_ADR018_OwnerCanModerate(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	ownerID := uuid.New()
	uploaderID := uuid.New()
	projectID := uuid.New()
	attachmentID := uuid.New()

	task := repository.Task{
		ID:        taskID,
		CreatorID: uploaderID,
		ProjectID: pgtype.UUID{Bytes: projectID, Valid: true},
	}
	project := repository.Project{
		ID:      projectID,
		OwnerID: ownerID,
	}
	attachment := repository.TaskAttachment{
		ID:         attachmentID,
		TaskID:     taskID,
		UserID:     uploaderID,
		StorageKey: "tasks/" + taskID.String() + "/doc.pdf",
	}

	deletedDB := false
	deletedStore := false
	mockRepo := &mockAttachmentQuerier{
		getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
			return task, nil
		},
		getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
			return project, nil
		},
		getTaskAttachmentByIDFn: func(_ context.Context, _ uuid.UUID) (repository.TaskAttachment, error) {
			return attachment, nil
		},
		deleteTaskAttachmentFn: func(_ context.Context, arg repository.DeleteTaskAttachmentParams) error {
			if arg.ID == attachmentID && arg.TaskID == taskID {
				deletedDB = true
			}
			return nil
		},
	}
	mockStore := &mockStorageClient{
		deleteFunc: func(_ context.Context, key string) error {
			if key == attachment.StorageKey {
				deletedStore = true
			}
			return nil
		},
	}

	svc := NewAttachmentService(mockRepo, mockStore, 10)
	err := svc.DeleteAttachment(ctx, ownerID, taskID, attachmentID)
	require.NoError(t, err)
	require.True(t, deletedDB)
	require.True(t, deletedStore)
}

func TestAttachmentService_ADR018_SoftDeletedProjectGets404(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	ownerID := uuid.New()
	projectID := uuid.New()
	attachmentID := uuid.New()

	task := repository.Task{
		ID:        taskID,
		CreatorID: ownerID,
		ProjectID: pgtype.UUID{Bytes: projectID, Valid: true},
	}
	project := repository.Project{
		ID:        projectID,
		OwnerID:   ownerID,
		DeletedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}, // Soft-deleted
	}

	mockRepo := &mockAttachmentQuerier{
		getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
			return task, nil
		},
		getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
			return project, nil
		},
	}

	svc := NewAttachmentService(mockRepo, &mockStorageClient{}, 10)

	t.Run("ListAttachments_Returns404", func(t *testing.T) {
		_, err := svc.ListAttachments(ctx, ownerID, taskID)
		require.ErrorIs(t, err, ErrTaskNotFound)
	})

	t.Run("GetAttachment_Returns404", func(t *testing.T) {
		_, _, err := svc.GetAttachment(ctx, ownerID, taskID, attachmentID)
		require.ErrorIs(t, err, ErrTaskNotFound)
	})

	t.Run("UploadAttachment_Returns404", func(t *testing.T) {
		validPDF := "%PDF-1.4 sample content"
		_, err := svc.UploadAttachment(ctx, ownerID, taskID, "file.pdf", int64(len(validPDF)), "application/pdf", strings.NewReader(validPDF))
		require.ErrorIs(t, err, ErrTaskNotFound)
	})

	t.Run("DeleteAttachment_Returns404", func(t *testing.T) {
		err := svc.DeleteAttachment(ctx, ownerID, taskID, attachmentID)
		require.ErrorIs(t, err, ErrTaskNotFound)
	})
}

func TestAttachmentService_AtomicUploadTransactions(t *testing.T) {
	ctx := context.Background()
	taskID := uuid.New()
	creatorID := uuid.New()
	projectID := uuid.New()

	task := repository.Task{
		ID:        taskID,
		CreatorID: creatorID,
		ProjectID: pgtype.UUID{Bytes: projectID, Valid: true},
	}
	project := repository.Project{
		ID:      projectID,
		OwnerID: creatorID,
	}

	t.Run("WithTx_Success_LocksAndCreatesAttachment", func(t *testing.T) {
		var lockedKeys []int64
		txExecuted := false

		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
			getProjectMemberFn: func(_ context.Context, _ repository.GetProjectMemberParams) (repository.ProjectMember, error) {
				return repository.ProjectMember{Role: "editor"}, nil
			},
			countAttachmentsByTaskIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return 1, nil
			},
			getTotalAttachmentSizeByUserIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return 100, nil
			},
			lockTaskAttachmentUploadFn: func(_ context.Context, key int64) error {
				lockedKeys = append(lockedKeys, key)
				return nil
			},
			createTaskAttachmentFn: func(_ context.Context, arg repository.CreateTaskAttachmentParams) (repository.TaskAttachment, error) {
				return repository.TaskAttachment{
					ID:          uuid.New(),
					TaskID:      arg.TaskID,
					UserID:      arg.UserID,
					FileName:    arg.FileName,
					FileSize:    arg.FileSize,
					ContentType: arg.ContentType,
					StorageKey:  arg.StorageKey,
				}, nil
			},
		}

		mockStore := &mockAttachmentStore{
			mockAttachmentQuerier: mockRepo,
			withTxFn: func(_ context.Context, fn func(q repository.Querier) error) error {
				txExecuted = true
				return fn(mockRepo)
			},
		}

		storageClient := &mockStorageClient{}
		svc := NewAttachmentService(mockStore, storageClient, 10, 5, 100)

		pdfContent := "%PDF-1.4 test atomic upload content"
		resp, err := svc.UploadAttachment(ctx, creatorID, taskID, "atomic.pdf", int64(len(pdfContent)), "application/pdf", strings.NewReader(pdfContent))
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.True(t, txExecuted, "WithTx must be executed")
		assert.Len(t, lockedKeys, 2, "Both user and task locks must be acquired")
		assert.True(t, lockedKeys[0] <= lockedKeys[1], "Locks must be ordered deterministically")
	})

	t.Run("WithTx_RollbackOnQuotaExceeded_CleansUpStorage", func(t *testing.T) {
		storageClient := &mockStorageClient{}
		deletedKey := ""
		storageClient.deleteFunc = func(_ context.Context, key string) error {
			deletedKey = key
			return nil
		}

		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
			getProjectMemberFn: func(_ context.Context, _ repository.GetProjectMemberParams) (repository.ProjectMember, error) {
				return repository.ProjectMember{Role: "editor"}, nil
			},
			countAttachmentsByTaskIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				// Pre-check returns 1, but inside transaction it returns 2 (max quota)
				return 2, nil
			},
			getTotalAttachmentSizeByUserIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return 100, nil
			},
		}

		preCheckDone := false
		mockRepo.countAttachmentsByTaskIDFn = func(_ context.Context, _ uuid.UUID) (int64, error) {
			if !preCheckDone {
				preCheckDone = true
				return 1, nil // Pre-check allows upload to storage
			}
			return 2, nil // Quota reached inside transaction!
		}

		mockStore := &mockAttachmentStore{
			mockAttachmentQuerier: mockRepo,
			withTxFn: func(_ context.Context, fn func(q repository.Querier) error) error {
				return fn(mockRepo)
			},
		}

		svc := NewAttachmentService(mockStore, storageClient, 10, 2, 100)

		pdfContent := "%PDF-1.4 test quota exceeded"
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "quota.pdf", int64(len(pdfContent)), "application/pdf", strings.NewReader(pdfContent))
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAttachmentQuotaExceeded)
		assert.NotEmpty(t, deletedKey, "Storage object must be deleted on transaction rollback")
	})

	t.Run("WithTx_StorageCleanupFailure_EnqueuesOrphanTask", func(t *testing.T) {
		storageClient := &mockStorageClient{
			deleteFunc: func(_ context.Context, _ string) error {
				return errors.New("minio network timeout")
			},
		}

		enqueuedCount := 0
		distributor := &mockTaskDistributor{
			distributeDeleteStorageObjectFn: func(_ context.Context, _ worker.DeleteStorageObjectPayload, _ ...asynq.Option) error {
				enqueuedCount++
				return nil
			},
		}

		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
			getProjectMemberFn: func(_ context.Context, _ repository.GetProjectMemberParams) (repository.ProjectMember, error) {
				return repository.ProjectMember{Role: "editor"}, nil
			},
			createTaskAttachmentFn: func(_ context.Context, _ repository.CreateTaskAttachmentParams) (repository.TaskAttachment, error) {
				return repository.TaskAttachment{}, errors.New("db unique constraint violation")
			},
		}

		mockStore := &mockAttachmentStore{
			mockAttachmentQuerier: mockRepo,
			withTxFn: func(_ context.Context, fn func(q repository.Querier) error) error {
				return fn(mockRepo)
			},
		}

		svc := NewAttachmentService(mockStore, storageClient, 10)
		svcImpl, ok := svc.(*attachmentService)
		require.True(t, ok)
		svcImpl.SetTaskDistributor(distributor)

		pdfContent := "%PDF-1.4 test orphan retry"
		_, err := svc.UploadAttachment(ctx, creatorID, taskID, "orphan.pdf", int64(len(pdfContent)), "application/pdf", strings.NewReader(pdfContent))
		require.Error(t, err)
		assert.Equal(t, 1, enqueuedCount, "Orphan cleanup retry task must be enqueued via distributor")
	})

	t.Run("ConcurrentUploads_QuotaEnforced_NMinusOneSucceed", func(t *testing.T) {
		const totalUploads = 6
		const allowedQuota = totalUploads - 1 // 5 succeed, 1 fails

		var mu sync.Mutex
		var currentCount atomic.Int64
		storageClient := &mockStorageClient{}

		mockRepo := &mockAttachmentQuerier{
			getTaskByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Task, error) {
				return task, nil
			},
			getProjectByIDFn: func(_ context.Context, _ uuid.UUID) (repository.Project, error) {
				return project, nil
			},
			getProjectMemberFn: func(_ context.Context, _ repository.GetProjectMemberParams) (repository.ProjectMember, error) {
				return repository.ProjectMember{Role: "editor"}, nil
			},
			countAttachmentsByTaskIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return currentCount.Load(), nil
			},
			getTotalAttachmentSizeByUserIDFn: func(_ context.Context, _ uuid.UUID) (int64, error) {
				return 100, nil
			},
			createTaskAttachmentFn: func(_ context.Context, arg repository.CreateTaskAttachmentParams) (repository.TaskAttachment, error) {
				currentCount.Add(1)
				return repository.TaskAttachment{
					ID:          uuid.New(),
					TaskID:      arg.TaskID,
					UserID:      arg.UserID,
					FileName:    arg.FileName,
					FileSize:    arg.FileSize,
					ContentType: arg.ContentType,
					StorageKey:  arg.StorageKey,
				}, nil
			},
		}

		mockStore := &mockAttachmentStore{
			mockAttachmentQuerier: mockRepo,
			withTxFn: func(_ context.Context, fn func(q repository.Querier) error) error {
				// Simulate advisory lock transaction serialization
				mu.Lock()
				defer mu.Unlock()
				return fn(mockRepo)
			},
		}

		svc := NewAttachmentService(mockStore, storageClient, 10, allowedQuota, 100)

		var wg sync.WaitGroup
		successCount := atomic.Int32{}
		quotaErrorCount := atomic.Int32{}

		for i := 0; i < totalUploads; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				fileName := fmt.Sprintf("concurrent_%d.pdf", idx)
				pdf := fmt.Sprintf("%%PDF-1.4 file payload %d", idx)
				_, err := svc.UploadAttachment(ctx, creatorID, taskID, fileName, int64(len(pdf)), "application/pdf", strings.NewReader(pdf))
				if err == nil {
					successCount.Add(1)
				} else if errors.Is(err, ErrAttachmentQuotaExceeded) {
					quotaErrorCount.Add(1)
				}
			}(i)
		}

		wg.Wait()
		assert.Equal(t, int32(allowedQuota), successCount.Load(), "Exactly N-1 uploads must succeed")
		assert.Equal(t, int32(1), quotaErrorCount.Load(), "Exactly 1 upload must fail with ErrAttachmentQuotaExceeded")
	})
}
