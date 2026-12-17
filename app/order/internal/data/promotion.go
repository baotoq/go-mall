package data

import (
	"gomall/app/order/internal/biz"
	"gomall/app/order/internal/promotion"
)

func NewCouponService(data *Data) biz.CouponService { return promotion.NewStore(data.sqlDB) }
