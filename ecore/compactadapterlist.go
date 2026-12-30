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
	"iter"
	"strconv"
)

// compactAdapters is the adapters of a CompactEStoreEObjectImpl: its only one, or the list of
// several. An object observed has one adapter most often: it holds this block of 24 bytes, not a
// list, its data and its header.
type compactAdapters struct {
	single EAdapter
	list   *notifierAdapterList // nil while there is one adapter
}

// compactAdapterList is the list of the adapters of an object, which holds them: a pointer to the
// object, made at each call of EAdapters without allocation.
type compactAdapterList struct {
	object *CompactEStoreEObjectImpl
}

// single returns the only adapter of the object, nil if it has none or a list.
func (l compactAdapterList) single() EAdapter {
	if a := l.object.adapters.Load(); a != nil {
		return a.single
	}
	return nil
}

// several returns the list of the adapters of the object, nil while it has none or one.
func (l compactAdapterList) several() *notifierAdapterList {
	if a := l.object.adapters.Load(); a != nil {
		return a.list
	}
	return nil
}

// asList returns the list of the adapters of the object, made with its only adapter if it has none.
func (l compactAdapterList) asList() *notifierAdapterList {
	for {
		current := l.object.adapters.Load()
		if current != nil && current.list != nil {
			return current.list
		}
		list := newNotifierAdapterList(&l.object.AbstractENotifier)
		if current != nil {
			list.data = append(list.data, current.single)
		}
		if l.object.adapters.CompareAndSwap(current, &compactAdapters{list: list}) {
			return list
		}
	}
}

func (l compactAdapterList) Add(element any) bool {
	if l.object.adapters.Load() == nil {
		adapter := element.(EAdapter)
		if l.object.adapters.CompareAndSwap(nil, &compactAdapters{single: adapter}) {
			adapter.SetTarget(l.object.AsENotifier())
			return true
		}
	}
	return l.asList().Add(element)
}

func (l compactAdapterList) AddAll(collection Collection) bool {
	return l.asList().AddAll(collection)
}

func (l compactAdapterList) Insert(index int, element any) bool {
	if index == 0 && l.object.adapters.Load() == nil {
		return l.Add(element)
	}
	return l.asList().Insert(index, element)
}

func (l compactAdapterList) InsertAll(index int, collection Collection) bool {
	return l.asList().InsertAll(index, collection)
}

func (l compactAdapterList) MoveObject(index int, element any) {
	l.asList().MoveObject(index, element)
}

func (l compactAdapterList) Move(oldIndex int, newIndex int) any {
	return l.asList().Move(oldIndex, newIndex)
}

func (l compactAdapterList) Set(index int, element any) any {
	return l.asList().Set(index, element)
}

func (l compactAdapterList) Remove(element any) bool {
	if list := l.several(); list != nil {
		return list.Remove(element)
	}
	current := l.object.adapters.Load()
	if current == nil || current.single != element {
		return false
	}
	if !l.object.adapters.CompareAndSwap(current, nil) {
		return l.Remove(element)
	}
	didRemoveAdapter(&l.object.AbstractENotifier, 0, current.single)
	return true
}

func (l compactAdapterList) RemoveAt(index int) any {
	if adapter := l.single(); adapter != nil && index == 0 && l.Remove(adapter) {
		return adapter
	}
	return l.asList().RemoveAt(index)
}

func (l compactAdapterList) RemoveRange(fromIndex int, toIndex int) {
	l.asList().RemoveRange(fromIndex, toIndex)
}

func (l compactAdapterList) RemoveAll(collection Collection) bool {
	if l.several() == nil {
		adapter := l.single()
		return adapter != nil && collection.Contains(adapter) && l.Remove(adapter)
	}
	return l.asList().RemoveAll(collection)
}

func (l compactAdapterList) Clear() {
	if list := l.several(); list != nil {
		list.Clear()
	} else if adapter := l.single(); adapter != nil {
		l.Remove(adapter)
	}
}

func (l compactAdapterList) Size() int {
	switch a := l.object.adapters.Load(); {
	case a == nil:
		return 0
	case a.list == nil:
		return 1
	default:
		return a.list.Size()
	}
}

func (l compactAdapterList) Empty() bool { return l.Size() == 0 }

func (l compactAdapterList) IndexOf(element any) int {
	if list := l.several(); list != nil {
		return list.IndexOf(element)
	}
	if adapter := l.single(); adapter != nil && adapter == element {
		return 0
	}
	return -1
}

func (l compactAdapterList) Contains(element any) bool { return l.IndexOf(element) != -1 }

func (l compactAdapterList) Get(index int) any {
	if list := l.several(); list != nil {
		return list.Get(index)
	}
	adapter := l.single()
	if adapter == nil || index != 0 {
		panic("Index out of bounds: index=" + strconv.Itoa(index) + " size=" + strconv.Itoa(l.Size()))
	}
	return adapter
}

func (l compactAdapterList) Iterator() EIterator { return &listIterator{list: l} }

func (l compactAdapterList) All() iter.Seq[any] {
	return func(yield func(any) bool) {
		for i := 0; i < l.Size(); i++ {
			if !yield(l.Get(i)) {
				return
			}
		}
	}
}

// ToArray returns the adapters, unchanged by the changes of the list, as notifierAdapterList.
func (l compactAdapterList) ToArray() []any {
	if list := l.several(); list != nil {
		return list.ToArray()
	}
	if adapter := l.single(); adapter != nil {
		return []any{adapter}
	}
	return []any{}
}
