package data

import (
	"context"
	"log/slog"
	"strings"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data/ent"
	entcategory "gomall/app/catalog/internal/data/ent/category"
	"gomall/pkg/audit"

	"github.com/google/uuid"
)

type categoryRepo struct {
	data *Data
	log  *slog.Logger
}

func NewCategoryRepo(data *Data, logger *slog.Logger) biz.CategoryRepo {
	return &categoryRepo{data: data, log: logger}
}

func (r *categoryRepo) Save(ctx context.Context, c *biz.Category) (*biz.Category, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := tx.Category.Create().
		SetName(c.Name).
		SetSlug(c.Slug)
	if c.Description != "" {
		q = q.SetDescription(c.Description)
	}
	out, err := q.Save(ctx)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, biz.ErrSlugConflict
		}
		return nil, err
	}
	if err := audit.Append(ctx, tx, audit.Record{ID: uuid.New(), Action: audit.CategoryCreated, Resource: out.ID}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return entToCategory(out), nil
}

func (r *categoryRepo) FindByID(ctx context.Context, id uuid.UUID) (*biz.Category, error) {
	out, err := r.data.db.Category.Get(ctx, id)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, biz.ErrCategoryNotFound
		}
		return nil, err
	}
	return entToCategory(out), nil
}

func (r *categoryRepo) Update(ctx context.Context, c *biz.Category) (*biz.Category, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := tx.Category.UpdateOneID(c.ID).
		SetName(c.Name).
		SetSlug(c.Slug)
	if c.Description != "" {
		q = q.SetDescription(c.Description)
	} else {
		q = q.ClearDescription()
	}
	out, err := q.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, biz.ErrCategoryNotFound
		}
		if isUniqueViolation(err) {
			return nil, biz.ErrSlugConflict
		}
		return nil, err
	}
	if err := audit.Append(ctx, tx, audit.Record{ID: uuid.New(), Action: audit.CategoryUpdated, Resource: out.ID}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return entToCategory(out), nil
}

func (r *categoryRepo) Delete(ctx context.Context, id uuid.UUID) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = tx.Category.DeleteOneID(id).Exec(ctx)
	if ent.IsNotFound(err) {
		return biz.ErrCategoryNotFound
	}
	if err != nil {
		return err
	}
	if err = audit.Append(ctx, tx, audit.Record{ID: uuid.New(), Action: audit.CategoryDeleted, Resource: id}); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *categoryRepo) DeleteAll(ctx context.Context) (int, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ids, err := tx.Category.Query().Order(entcategory.ByID()).IDs(ctx)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, id := range ids {
		n, err := tx.Category.Delete().Where(entcategory.ID(id)).Exec(ctx)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		if err = audit.Append(ctx, tx, audit.Record{ID: uuid.New(), Action: audit.CategoryDeleted, Resource: id}); err != nil {
			return 0, err
		}
		deleted += n
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

func (r *categoryRepo) List(ctx context.Context, f biz.ListCategoriesFilter) (*biz.ListCategoriesResult, error) {
	page, pageSize := normalizePage(f.Page, f.PageSize)
	offset := int((page - 1) * pageSize)

	total, err := r.data.db.Category.Query().Count(ctx)
	if err != nil {
		return nil, err
	}

	rows, err := r.data.db.Category.Query().
		Offset(offset).
		Limit(int(pageSize)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	cats := make([]*biz.Category, len(rows))
	for i, row := range rows {
		cats[i] = entToCategory(row)
	}

	return &biz.ListCategoriesResult{
		Categories: cats,
		Total:      int64(total),
		Page:       page,
		PageSize:   pageSize,
	}, nil
}

func entToCategory(e *ent.Category) *biz.Category {
	c := &biz.Category{
		ID:        e.ID,
		Name:      e.Name,
		Slug:      e.Slug,
		CreatedAt: e.CreatedAt,
		UpdatedAt: e.UpdatedAt,
	}
	if e.Description != nil {
		c.Description = *e.Description
	}
	return c
}

func isUniqueViolation(err error) bool {
	return strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate")
}

func normalizePage(page, pageSize int32) (int32, int32) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}
