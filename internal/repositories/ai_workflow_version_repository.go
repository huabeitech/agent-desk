package repositories

import (
	"agent-desk/internal/models"
	"agent-desk/internal/pkg/enums"
	"agent-desk/internal/pkg/httpx/params"

	"github.com/mlogclub/simple/sqls"
	"gorm.io/gorm"
)

var AIWorkflowVersionRepository = newAIWorkflowVersionRepository()

func newAIWorkflowVersionRepository() *aiWorkflowVersionRepository {
	return &aiWorkflowVersionRepository{}
}

type aiWorkflowVersionRepository struct{}

func (r *aiWorkflowVersionRepository) Get(db *gorm.DB, id int64) *models.AIWorkflowVersion {
	ret := &models.AIWorkflowVersion{}
	if err := db.First(ret, "id = ?", id).Error; err != nil {
		return nil
	}
	return ret
}

func (r *aiWorkflowVersionRepository) Find(db *gorm.DB, cnd *sqls.Cnd) (list []models.AIWorkflowVersion) {
	cnd.Find(db, &list)
	return
}

func (r *aiWorkflowVersionRepository) FindPageByParams(db *gorm.DB, params *params.QueryParams) (list []models.AIWorkflowVersion, paging *sqls.Paging) {
	return r.FindPageByCnd(db, &params.Cnd)
}

func (r *aiWorkflowVersionRepository) FindPageByCnd(db *gorm.DB, cnd *sqls.Cnd) (list []models.AIWorkflowVersion, paging *sqls.Paging) {
	cnd.Find(db, &list)
	count := cnd.Count(db, &models.AIWorkflowVersion{})
	paging = &sqls.Paging{
		Page:  cnd.Paging.Page,
		Limit: cnd.Paging.Limit,
		Total: count,
	}
	return
}

func (r *aiWorkflowVersionRepository) Create(db *gorm.DB, t *models.AIWorkflowVersion) error {
	return db.Create(t).Error
}

func (r *aiWorkflowVersionRepository) MaxVersionByWorkflowID(db *gorm.DB, workflowID int64) int {
	var maxVersion int
	db.Model(&models.AIWorkflowVersion{}).
		Where("workflow_id = ?", workflowID).
		Select("COALESCE(MAX(version), 0)").
		Scan(&maxVersion)
	return maxVersion
}

type PublishedWorkflowVersion struct {
	ID      int64
	Name    string
	Version int
}

// ListPublishedOptions includes older published versions because Agents can stay pinned to them.
func (r *aiWorkflowVersionRepository) ListPublishedOptions(db *gorm.DB) ([]PublishedWorkflowVersion, error) {
	versions := make([]PublishedWorkflowVersion, 0)
	err := db.Table("t_ai_workflow_version AS v").
		Select("v.id, w.name, v.version").
		Joins("JOIN t_ai_workflow AS w ON w.id = v.workflow_id").
		Where("v.status = ? AND w.status = ? AND w.published_version_id > 0", enums.StatusOk, enums.StatusOk).
		Order("w.name ASC, w.id ASC, v.version DESC").
		Scan(&versions).Error
	return versions, err
}
