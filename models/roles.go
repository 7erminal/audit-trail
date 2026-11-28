package models

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/beego/beego/v2/client/orm"
)

type Roles struct {
	RoleId       int64     `orm:"auto"`
	Role         string    `orm:"size(100)"`
	Description  string    `orm:"size(500)"`
	DateCreated  time.Time `orm:"type(datetime)"`
	DateModified time.Time `orm:"type(datetime)"`
	CreatedBy    int
	ModifiedBy   int
	Active       int
}

func init() {
	orm.RegisterModel(new(Roles))
}

// AddRoles insert a new Roles into database and returns
// last inserted Id on success.
func AddRoles(ctx context.Context, m *Roles) (id int64, err error) {
	o := orm.NewOrm()
	id, err = o.InsertWithCtx(WriteContext(ctx), m)
	return
}

// GetRolesById retrieves Roles by Id. Returns error if
// Id doesn't exist
func GetRolesById(ctx context.Context, id int64) (v *Roles, err error) {
	o := orm.NewOrm()
	v = &Roles{RoleId: id}
	if err = o.QueryTable(new(Roles)).Filter("RoleId", id).RelatedSel().OneWithCtx(ctx, v); err == nil {
		return v, nil
	}
	return nil, err
}

// GetRolesById retrieves Roles by Id. Returns error if
// Id doesn't exist
func GetRolesByName(ctx context.Context, roleName string) (v *Roles, err error) {
	o := orm.NewOrm()
	v = &Roles{Role: roleName}
	if err = o.QueryTable(new(Roles)).Filter("Role", roleName).RelatedSel().OneWithCtx(ctx, v); err == nil {
		return v, nil
	}
	return nil, err
}

// GetAllRoles retrieves all Roles matches certain condition. Returns empty list if
// no records exist
func GetAllRoles(ctx context.Context, query map[string]string, fields []string, sortby []string, order []string,
	offset int64, limit int64) (ml []interface{}, err error) {
	o := orm.NewOrm()
	qs := o.QueryTable(new(Roles))
	// query k=v
	for k, v := range query {
		// rewrite dot-notation to Object__Attribute
		k = strings.Replace(k, ".", "__", -1)
		qs = qs.Filter(k, v)
	}
	// order by:
	var sortFields []string
	if len(sortby) != 0 {
		if len(sortby) == len(order) {
			// 1) for each sort field, there is an associated order
			for i, v := range sortby {
				orderby := ""
				if order[i] == "desc" {
					orderby = "-" + v
				} else if order[i] == "asc" {
					orderby = v
				} else {
					return nil, errors.New("Error: Invalid order. Must be either [asc|desc]")
				}
				sortFields = append(sortFields, orderby)
			}
			qs = qs.OrderBy(sortFields...)
		} else if len(sortby) != len(order) && len(order) == 1 {
			// 2) there is exactly one order, all the sorted fields will be sorted by this order
			for _, v := range sortby {
				orderby := ""
				if order[0] == "desc" {
					orderby = "-" + v
				} else if order[0] == "asc" {
					orderby = v
				} else {
					return nil, errors.New("Error: Invalid order. Must be either [asc|desc]")
				}
				sortFields = append(sortFields, orderby)
			}
		} else if len(sortby) != len(order) && len(order) != 1 {
			return nil, errors.New("Error: 'sortby', 'order' sizes mismatch or 'order' size is not 1")
		}
	} else {
		if len(order) != 0 {
			return nil, errors.New("Error: unused 'order' fields")
		}
	}

	var l []Roles
	qs = qs.OrderBy(sortFields...).RelatedSel()
	if _, err = qs.Limit(limit, offset).AllWithCtx(ctx, &l, fields...); err == nil {
		if len(fields) == 0 {
			for _, v := range l {
				ml = append(ml, v)
			}
		} else {
			// trim unused fields
			for _, v := range l {
				m := make(map[string]interface{})
				val := reflect.ValueOf(v)
				for _, fname := range fields {
					m[fname] = val.FieldByName(fname).Interface()
				}
				ml = append(ml, m)
			}
		}
		return ml, nil
	}
	return nil, err
}

// UpdateRoles updates Roles by Id and returns error if
// the record to be updated doesn't exist
func UpdateRolesById(ctx context.Context, m *Roles) (err error) {
	ctx = WriteContext(ctx)
	o := orm.NewOrm()
	v := Roles{RoleId: m.RoleId}
	// ascertain id exists in the database
	if err = o.ReadWithCtx(ctx, &v); err == nil {
		_, err = o.UpdateWithCtx(ctx, m)
	}
	return
}

// DeleteRoles deletes Roles by Id and returns error if
// the record to be deleted doesn't exist
func DeleteRoles(ctx context.Context, id int64) (err error) {
	ctx = WriteContext(ctx)
	o := orm.NewOrm()
	v := Roles{RoleId: id}
	// ascertain id exists in the database
	if err = o.ReadWithCtx(ctx, &v); err == nil {
		_, err = o.DeleteWithCtx(ctx, &Roles{RoleId: id})
	}
	return
}
