package data

import (
	"context"
	"log/slog"

	"gomall/app/catalog/internal/biz"
	"gomall/app/catalog/internal/data/ent"
	"gomall/app/catalog/internal/data/ent/predicate"
	entproduct "gomall/app/catalog/internal/data/ent/product"
	"gomall/app/catalog/internal/data/ent/stockreservation"

	"github.com/google/uuid"
)

type productRepo struct {
	data *Data
	log  *slog.Logger
}

func NewProductRepo(data *Data, logger *slog.Logger) biz.ProductRepo {
	return &productRepo{data: data, log: logger}
}

func (r *productRepo) Save(ctx context.Context, p *biz.Product) (*biz.Product, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := tx.Product.Create().
		SetName(p.Name).
		SetSlug(p.Slug).
		SetPriceCents(p.PriceCents).
		SetStock(p.Stock)

	if p.Currency != "" {
		q = q.SetCurrency(p.Currency)
	}
	if p.Description != "" {
		q = q.SetDescription(p.Description)
	}
	if p.ImageURL != "" {
		q = q.SetImageURL(p.ImageURL)
	}
	if p.Theme != "" {
		q = q.SetTheme(entproduct.Theme(p.Theme))
	}
	if p.CategoryID != nil {
		q = q.SetCategoryID(*p.CategoryID)
	}

	out, err := q.Save(ctx)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, biz.ErrSlugConflict
		}
		return nil, err
	}
	if err = r.data.productEvent(ctx, tx, "product.created", out.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return entToProduct(out), nil
}

func (r *productRepo) FindByID(ctx context.Context, id uuid.UUID) (*biz.Product, error) {
	out, err := r.data.db.Product.Get(ctx, id)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, biz.ErrProductNotFound
		}
		return nil, err
	}
	return entToProduct(out), nil
}

func (r *productRepo) Update(ctx context.Context, p *biz.Product) (*biz.Product, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := tx.Product.UpdateOneID(p.ID).
		SetName(p.Name).
		SetSlug(p.Slug).
		SetPriceCents(p.PriceCents)
	if !p.PreserveStock {
		q.SetStock(p.Stock)
	}

	if p.Theme != "" {
		q = q.SetTheme(entproduct.Theme(p.Theme))
	}

	if p.Currency != "" {
		q = q.SetCurrency(p.Currency)
	}
	if p.Description != "" {
		q = q.SetDescription(p.Description)
	} else {
		q = q.ClearDescription()
	}
	if p.ImageURL != "" {
		q = q.SetImageURL(p.ImageURL)
	} else {
		q = q.ClearImageURL()
	}
	if p.CategoryID != nil {
		q = q.SetCategoryID(*p.CategoryID)
	} else {
		q = q.ClearCategoryID()
	}

	out, err := q.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, biz.ErrProductNotFound
		}
		if isUniqueViolation(err) {
			return nil, biz.ErrSlugConflict
		}
		return nil, err
	}
	if err = r.data.productEvent(ctx, tx, "product.updated", out.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return entToProduct(out), nil
}

// Lock the SKU before checking its reservations. A concurrent Reserve either
// commits first (visible to the next statement) or observes the deleted SKU.
func lockForDelete(ctx context.Context, tx *ent.Tx, id uuid.UUID) error {
	if _, err := tx.ExecContext(ctx, "SELECT id FROM products WHERE id=$1 FOR UPDATE", id); err != nil {
		return err
	}
	held, err := tx.StockReservation.Query().Where(stockreservation.ProductID(id), stockreservation.StatusEQ(stockreservation.StatusReserved)).Exist(ctx)
	if err != nil {
		return err
	}
	if held {
		return biz.ErrProductReserved
	}
	return nil
}

func (r *productRepo) Delete(ctx context.Context, id uuid.UUID) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockForDelete(ctx, tx, id); err != nil {
		return err
	}
	err = tx.Product.DeleteOneID(id).Exec(ctx)
	if ent.IsNotFound(err) {
		return biz.ErrProductNotFound
	}
	if err != nil {
		return err
	}
	if err = r.data.productEvent(ctx, tx, "product.deleted", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *productRepo) DeleteAll(ctx context.Context) (int, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ids, err := tx.Product.Query().Order(entproduct.ByID()).IDs(ctx)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err = lockForDelete(ctx, tx, id); err != nil {
			return 0, err
		}
		n, err := tx.Product.Delete().Where(entproduct.ID(id)).Exec(ctx)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		if err = r.data.productEvent(ctx, tx, "product.deleted", id); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return len(ids), nil
}

func (r *productRepo) List(ctx context.Context, f biz.ListProductsFilter) (*biz.ListProductsResult, error) {
	page, pageSize := normalizePage(f.Page, f.PageSize)
	offset := int((page - 1) * pageSize)

	var preds []predicate.Product
	if f.Q != "" {
		preds = append(preds,
			entproduct.Or(
				entproduct.NameContainsFold(f.Q),
				entproduct.DescriptionContainsFold(f.Q),
			),
		)
	}
	if f.CategoryID != nil {
		preds = append(preds, entproduct.CategoryID(*f.CategoryID))
	}
	if f.MinPrice != nil {
		preds = append(preds, entproduct.PriceCentsGTE(*f.MinPrice))
	}
	if f.MaxPrice != nil {
		preds = append(preds, entproduct.PriceCentsLTE(*f.MaxPrice))
	}

	q := r.data.db.Product.Query().Where(preds...)

	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, err
	}

	q = q.Offset(offset).Limit(int(pageSize))
	switch f.Sort {
	case "price_asc":
		q = q.Order(ent.Asc(entproduct.FieldPriceCents))
	case "price_desc":
		q = q.Order(ent.Desc(entproduct.FieldPriceCents))
	default:
		q = q.Order(ent.Desc(entproduct.FieldCreatedAt))
	}

	rows, err := q.All(ctx)
	if err != nil {
		return nil, err
	}

	products := make([]*biz.Product, len(rows))
	for i, row := range rows {
		products[i] = entToProduct(row)
	}

	return &biz.ListProductsResult{
		Products: products,
		Total:    int64(total),
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func entToProduct(e *ent.Product) *biz.Product {
	p := &biz.Product{
		ID:         e.ID,
		Name:       e.Name,
		Slug:       e.Slug,
		PriceCents: e.PriceCents,
		Currency:   e.Currency,
		Theme:      string(e.Theme),
		Stock:      e.Stock,
		CreatedAt:  e.CreatedAt,
		UpdatedAt:  e.UpdatedAt,
	}
	if e.Description != nil {
		p.Description = *e.Description
	}
	if e.ImageURL != nil {
		p.ImageURL = *e.ImageURL
	}
	if e.CategoryID != nil {
		p.CategoryID = e.CategoryID
	}
	return p
}
