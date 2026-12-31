// *****************************************************************************
// Copyright(c) 2021 MASA Group
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.
//
// *****************************************************************************

package ecore

import (
	"testing"
)

// BenchmarkBasicNotifyingList_WriteWithoutAdapters writes a list then an attribute of a new object
// without adapters: neither requires a notification.
func BenchmarkBasicNotifyingList_WriteWithoutAdapters(b *testing.B) {
	c := GetFactory().CreateEClass()
	many := GetFactory().CreateEAttribute()
	many.SetUpperBound(-1)
	many.SetEType(GetPackage().GetEInt())
	single := GetFactory().CreateEAttribute()
	single.SetEType(GetPackage().GetEInt())
	c.GetEStructuralFeatures().AddAll(NewImmutableEList([]any{many, single}))
	b.ReportAllocs()
	for b.Loop() {
		o := NewDynamicEObjectImpl()
		o.SetEClass(c)
		o.EGet(many).(EList).Add(1)
		o.ESet(single, 1000)
		o.ESet(single, 1001)
	}
}

// BenchmarkNotifyingLists_Write measures the changes of the notifying lists of 16 objects, without
// adapters: a basic list, the one of a generated class and a store list without store.
func BenchmarkNotifyingLists_Write(b *testing.B) {
	c := GetFactory().CreateEClass()
	many := GetFactory().CreateEReference()
	many.SetUpperBound(-1)
	many.SetEType(c)
	c.GetEStructuralFeatures().Add(many)
	owner := NewDynamicEObjectImpl()
	owner.SetEClass(c)
	objects := make([]any, 16)
	for i := range objects {
		objects[i] = NewDynamicEObjectImpl()
	}
	added := []any{NewDynamicEObjectImpl(), NewDynamicEObjectImpl()}
	for _, kind := range []struct {
		name string
		list EList
	}{
		{"basic", NewBasicENotifyingList()},
		{"object", NewBasicEObjectList(owner, 0, -1, false, false, false, false, false)},
		{"store", NewEStoreList(owner, many, nil)},
	} {
		l := kind.list
		l.AddAll(NewImmutableEList(objects))
		run := func(op string, f func(i int)) {
			b.Run(kind.name+"/"+op, func(b *testing.B) {
				b.ReportAllocs()
				i := 0
				for b.Loop() {
					f(i)
					i++
				}
			})
		}
		run("Add, RemoveAt", func(int) { l.Add(added[0]); l.RemoveAt(16) })
		run("Insert, Remove", func(int) { l.Insert(0, added[0]); l.Remove(added[0]) })
		run("AddAll, RemoveAll", func(int) {
			values := NewImmutableEList(added)
			l.AddAll(values)
			l.RemoveAll(values)
		})
		run("Set", func(i int) { l.Set(0, added[i&1]) })
		run("Move", func(int) { l.Move(1, 2) })
		run("Clear, AddAll", func(int) { l.Clear(); l.AddAll(NewImmutableEList(objects)) })
	}
}
