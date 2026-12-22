package resolvers

import (
	"context"
	"strings"
	"time"

	deliverypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/delivery"
	inventorypb "github.com/marees-godev/GoCart-Server/contracts/protobuf/inventory"
	merchantpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/merchant"
	userpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/user"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/graphql/model"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
)

func toModelUser(u *userpb.User) *model.User {
	if u == nil {
		return nil
	}
	fn := u.FirstName
	ln := u.LastName
	ca := u.CreatedAt
	st := u.Status
	var ph *string
	if u.Phone != "" {
		p := u.Phone
		ph = &p
	}
	var gender *model.Gender
	if u.Gender != nil && *u.Gender != "" {
		g := model.Gender(*u.Gender)
		if g.IsValid() {
			gender = &g
		}
	}
	return &model.User{
		ID:             u.Id,
		Email:          u.Email,
		FirstName:      &fn,
		LastName:       &ln,
		Phone:          ph,
		Username:       u.Username,
		AlternatePhone: u.AlternatePhone,
		DateOfBirth:    u.DateOfBirth,
		Gender:         gender,
		Bio:            u.Bio,
		AvatarURL:      u.AvatarUrl,
		Status:         &st,
		CreatedAt:      &ca,
		UpdatedAt:      u.UpdatedAt,
	}
}

func toModelMerchant(m *merchantpb.MerchantResponseData) *model.Merchant {
	if m == nil {
		return nil
	}
	res := &model.Merchant{
		ID:           m.Id,
		BusinessName: m.BusinessName,
		Status:       model.MerchantStatus(m.Status.String()),
	}
	if m.FirstName != "" {
		fn := m.FirstName
		res.FirstName = &fn
	}
	if m.LastName != "" {
		ln := m.LastName
		res.LastName = &ln
	}
	if m.CreatedAt != nil {
		ca := m.CreatedAt.AsTime().Format(time.RFC3339)
		res.CreatedAt = &ca
	}
	if m.UpdatedAt != nil {
		ua := m.UpdatedAt.AsTime().Format(time.RFC3339)
		res.UpdatedAt = &ua
	}
	if m.DeletedAt != nil {
		da := m.DeletedAt.AsTime().Format(time.RFC3339)
		res.DeletedAt = &da
	}
	if m.PanCardNumber != "" {
		tid := m.PanCardNumber
		res.PanCardNumber = &tid
	}
	if m.BusinessEmail != "" {
		be := m.BusinessEmail
		res.BusinessEmail = &be
	}
	if m.BusinessPhone != "" {
		bp := m.BusinessPhone
		res.BusinessPhone = &bp
	}
	if m.RejectionReason != "" {
		rr := m.RejectionReason
		res.RejectionReason = &rr
	}
	return res
}

func toModelMerchantAppeal(a *merchantpb.MerchantAppealData) *model.MerchantAppeal {
	if a == nil {
		return nil
	}
	res := &model.MerchantAppeal{
		ID:         a.Id,
		MerchantID: a.MerchantId,
		Reason:     a.Reason,
		Status:     a.Status,
	}
	if a.AdminComment != "" {
		comment := a.AdminComment
		res.AdminComment = &comment
	}
	if a.ReviewedAt != nil {
		reviewedAt := a.ReviewedAt.AsTime().Format(time.RFC3339)
		res.ReviewedAt = &reviewedAt
	}
	if a.CreatedAt != nil {
		res.CreatedAt = a.CreatedAt.AsTime().Format(time.RFC3339)
	}
	if a.UpdatedAt != nil {
		res.UpdatedAt = a.UpdatedAt.AsTime().Format(time.RFC3339)
	}
	return res
}

func toModelAddress(a *userpb.Address) *model.Address {
	if a == nil {
		return nil
	}
	var label, fullName, phoneNumber, emailAddress, createdAt, updatedAt *string
	if a.Label != "" {
		l := a.Label
		label = &l
	}
	if a.FullName != "" {
		fn := a.FullName
		fullName = &fn
	}
	if a.PhoneNumber != "" {
		pn := a.PhoneNumber
		phoneNumber = &pn
	}
	if a.EmailAddress != "" {
		ea := a.EmailAddress
		emailAddress = &ea
	}
	if a.CreatedAt != "" {
		ca := a.CreatedAt
		createdAt = &ca
	}
	if a.UpdatedAt != "" {
		ua := a.UpdatedAt
		updatedAt = &ua
	}

	return &model.Address{
		ID:           a.Id,
		UserID:       a.UserId,
		Label:        label,
		FullName:     fullName,
		PhoneNumber:  phoneNumber,
		EmailAddress: emailAddress,
		AddressLine:  a.AddressLine,
		City:         a.City,
		State:        a.State,
		PostalCode:   a.PostalCode,
		Country:      a.Country,
		IsDefault:    a.IsDefault,
		CreatedAt:    createdAt,
		UpdatedAt:    updatedAt,
	}
}

func toModelAddressList(list []*userpb.Address) []*model.Address {
	if list == nil {
		return []*model.Address{}
	}
	res := make([]*model.Address, len(list))
	for i, a := range list {
		res[i] = toModelAddress(a)
	}
	return res
}

func mapInventoryItem(inv *inventorypb.InventoryItem) *model.InventoryItem {
	if inv == nil {
		return nil
	}
	var variantID *string
	if inv.VariantId != "" {
		v := inv.VariantId
		variantID = &v
	}
	var warehouseID *string
	if inv.WarehouseId != "" {
		w := inv.WarehouseId
		warehouseID = &w
	}
	var createdAt *string
	if inv.CreatedAt != "" {
		c := inv.CreatedAt
		createdAt = &c
	}
	return &model.InventoryItem{
		InventoryID:       inv.InventoryId,
		WarehouseID:       warehouseID,
		ProductID:         inv.ProductId,
		VariantID:         variantID,
		Sku:               inv.Sku,
		AvailableQuantity: int(inv.AvailableQuantity),
		ReservedQuantity:  int(inv.ReservedQuantity),
		LowStockThreshold: int(inv.LowStockThreshold),
		UpdatedAt:         inv.UpdatedAt,
		CreatedAt:         createdAt,
	}
}

func toModelDelivery(d *deliverypb.Delivery) *model.Delivery {
	if d == nil {
		return nil
	}
	res := &model.Delivery{
		ID:                            d.Id,
		OrderID:                       d.OrderId,
		Status:                        model.DeliveryStatus(d.Status),
		DeliveryPartner:               d.DeliveryPartner,
		IsEstimatedDeliveryGuaranteed: false,
	}
	if d.TrackingNumber != "" {
		res.TrackingNumber = &d.TrackingNumber
	}
	if d.EstimatedDeliveryAt != "" {
		res.EstimatedDeliveryAt = &d.EstimatedDeliveryAt
	}
	if d.EstimatedDeliveryNote != "" {
		note := d.EstimatedDeliveryNote
		res.EstimatedDeliveryNote = &note
	}
	if d.DeliveredAt != "" {
		res.DeliveredAt = &d.DeliveredAt
	}
	if d.ShippingAddress != "" {
		res.ShippingAddress = &d.ShippingAddress
	}
	if d.ShippingAddressId != "" {
		res.ShippingAddressID = &d.ShippingAddressId
	}
	if d.ContactNumber != "" {
		res.ContactNumber = &d.ContactNumber
	}
	if d.CreatedAt != "" {
		res.CreatedAt = &d.CreatedAt
	}
	if d.UpdatedAt != "" {
		res.UpdatedAt = &d.UpdatedAt
	}
	res.TrackingUpdates = toModelDeliveryTrackingUpdates(d.TrackingUpdates)
	return res
}

func toModelDeliveryTrackingUpdates(updates []*deliverypb.DeliveryTrackingUpdate) []*model.DeliveryTrackingUpdate {
	res := make([]*model.DeliveryTrackingUpdate, 0, len(updates))
	for _, u := range updates {
		if u == nil {
			continue
		}
		item := &model.DeliveryTrackingUpdate{
			ID:        u.Id,
			Status:    model.DeliveryStatus(u.Status),
			CreatedAt: u.CreatedAt,
		}
		if u.Location != "" {
			loc := u.Location
			item.Location = &loc
		}
		if u.Notes != "" {
			notes := u.Notes
			item.Notes = &notes
		}
		res = append(res, item)
	}
	return res
}

func toModelDeliveryPartnerProfile(p *deliverypb.DeliveryPartnerProfile) *model.DeliveryPartnerProfile {
	if p == nil {
		return nil
	}
	var companyName *string
	if strings.TrimSpace(p.CompanyName) != "" {
		cn := strings.TrimSpace(p.CompanyName)
		companyName = &cn
	}
	var contactNumber *string
	if strings.TrimSpace(p.ContactNumber) != "" {
		c := strings.TrimSpace(p.ContactNumber)
		contactNumber = &c
	}
	status := model.PartnerApprovalStatus(p.ApprovalStatus)
	if !status.IsValid() {
		status = model.PartnerApprovalStatusPending
	}
	var gstin *string
	if strings.TrimSpace(p.Gstin) != "" {
		g := strings.TrimSpace(p.Gstin)
		gstin = &g
	}
	res := &model.DeliveryPartnerProfile{
		ID:              p.Id,
		PartnerID:       p.PartnerId,
		CompanyName:     companyName,
		Email:           p.Email,
		ContactNumber:   contactNumber,
		Gstin:           gstin,
		IsGstinVerified: p.IsGstinVerified,
		IsActive:        p.IsActive,
		ApprovalStatus:  status,
	}
	if strings.TrimSpace(p.RejectionReason) != "" {
		r := strings.TrimSpace(p.RejectionReason)
		res.RejectionReason = &r
	}
	if strings.TrimSpace(p.AppealReason) != "" {
		a := strings.TrimSpace(p.AppealReason)
		res.AppealReason = &a
	}
	if strings.TrimSpace(p.DeactivationReason) != "" {
		dr := strings.TrimSpace(p.DeactivationReason)
		res.DeactivationReason = &dr
	}
	if p.DeletionReason != nil && strings.TrimSpace(*p.DeletionReason) != "" {
		dr := strings.TrimSpace(*p.DeletionReason)
		res.DeletionReason = &dr
	}
	if p.AppealedAt != "" {
		res.AppealedAt = &p.AppealedAt
	}
	if p.DeactivatedAt != "" {
		res.DeactivatedAt = &p.DeactivatedAt
	}
	if p.DeletedAt != "" {
		res.DeletedAt = &p.DeletedAt
	}
	if p.CreatedAt != "" {
		res.CreatedAt = &p.CreatedAt
	}
	if p.UpdatedAt != "" {
		res.UpdatedAt = &p.UpdatedAt
	}
	return res
}

func toModelWarehouse(w *inventorypb.Warehouse) *model.Warehouse {
	if w == nil {
		return nil
	}
	res := &model.Warehouse{
		ID:         w.Id,
		Name:       w.Name,
		Code:       w.Code,
		Street:     w.Street,
		City:       w.City,
		State:      w.State,
		PostalCode: w.PostalCode,
		IsActive:   w.IsActive,
	}
	if w.DeliveryPartnerId != "" {
		dpID := w.DeliveryPartnerId
		res.DeliveryPartnerID = &dpID
	}
	if w.StoreId != "" {
		sID := w.StoreId
		res.StoreID = &sID
	}
	if w.CreatedAt != "" {
		res.CreatedAt = &w.CreatedAt
	}
	if w.UpdatedAt != "" {
		res.UpdatedAt = &w.UpdatedAt
	}
	return res
}

func resolveDeliveryPartnerID(ctx context.Context, inputPartnerID *string) (string, error) {
	userCtx, ok := auth.UserFromContext(ctx)
	if !ok || userCtx == nil {
		if u, ok2 := auth.FromContext(ctx); ok2 && u != nil {
			userCtx = u
			ok = true
		}
	}
	if !ok || userCtx == nil {
		return "", appErrors.Unauthorized("authentication required")
	}

	targetPartnerID := userCtx.PartnerID
	if targetPartnerID == "" && strings.EqualFold(userCtx.Role, auth.RoleDeliveryPartner) {
		targetPartnerID = userCtx.UserID
	}

	if inputPartnerID != nil && strings.TrimSpace(*inputPartnerID) != "" {
		if strings.EqualFold(userCtx.Role, auth.RoleAdmin) || targetPartnerID == "" || strings.EqualFold(targetPartnerID, strings.TrimSpace(*inputPartnerID)) {
			targetPartnerID = strings.TrimSpace(*inputPartnerID)
		} else {
			return "", appErrors.Forbidden("you can only manage your own warehouses")
		}
	}

	if strings.TrimSpace(targetPartnerID) == "" {
		return "", appErrors.BadRequest("delivery_partner_id is mandatory to proceed")
	}
	return strings.TrimSpace(targetPartnerID), nil
}

func toModelLocationDetails(loc *userpb.LocationInfo) *model.LocationDetails {
	if loc == nil {
		return nil
	}
	postOffices := make([]*model.PostOffice, 0, len(loc.PostOffices))
	for _, po := range loc.PostOffices {
		if po == nil {
			continue
		}
		var branchType, deliveryStatus, circle, district, division, region, state, country *string
		if po.BranchType != "" {
			bt := po.BranchType
			branchType = &bt
		}
		if po.DeliveryStatus != "" {
			ds := po.DeliveryStatus
			deliveryStatus = &ds
		}
		if po.Circle != "" {
			c := po.Circle
			circle = &c
		}
		if po.District != "" {
			d := po.District
			district = &d
		}
		if po.Division != "" {
			div := po.Division
			division = &div
		}
		if po.Region != "" {
			r := po.Region
			region = &r
		}
		if po.State != "" {
			s := po.State
			state = &s
		}
		if po.Country != "" {
			ct := po.Country
			country = &ct
		}
		postOffices = append(postOffices, &model.PostOffice{
			Name:           po.Name,
			BranchType:     branchType,
			DeliveryStatus: deliveryStatus,
			Circle:         circle,
			District:       district,
			Division:       division,
			Region:         region,
			State:          state,
			Country:        country,
			Pincode:        po.Pincode,
		})
	}

	return &model.LocationDetails{
		Pincode:     loc.Pincode,
		Country:     loc.Country,
		State:       loc.State,
		District:    loc.District,
		PostOffices: postOffices,
	}
}
