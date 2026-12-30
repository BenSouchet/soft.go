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
	// single is the only adapter, an array for ToArray to give it without allocation: it is never
	// written once the block is published.
	single [1]any
	list   *notifierAdapterList // nil while there is one adapter
}

// compactAdapterList is the list of the adapters of an object, which holds them: a pointer to the
// object, made at each call of EAdapters without allocation.
type compactAdapterList struct {
	object *CompactEStoreEObjectImpl
}

// adapters returns the only adapter of the object, or the list of its several ones, both nil if it
// has none: read at once, so that a list made meanwhile is not taken for no adapter.
func (l compactAdapterList) adapters() (single any, list *notifierAdapterList) {
	if a := l.object.adapters.Load(); a != nil {
		return a.single[0], a.list
	}
	return nil, nil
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
			list.data = append(list.data, current.single[0])
		}
		if l.object.adapters.CompareAndSwap(current, &compactAdapters{list: list}) {
			return list
		}
	}
}

func (l compactAdapterList) Add(element any) bool {
	if l.object.adapters.Load() == nil {
		adapter := element.(EAdapter)
		if l.object.adapters.CompareAndSwap(nil, &compactAdapters{single: [1]any{adapter}}) {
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
	for {
		current := l.object.adapters.Load()
		switch {
		case current == nil:
			return false
		case current.list != nil:
			return current.list.Remove(element)
		case current.single[0] != element:
			return false
		case l.object.adapters.CompareAndSwap(current, nil):
			didRemoveAdapter(&l.object.AbstractENotifier, 0, element.(EAdapter))
			return true
		}
	}
}

func (l compactAdapterList) RemoveAt(index int) any {
	if adapter, _ := l.adapters(); adapter != nil && index == 0 && l.Remove(adapter) {
		return adapter
	}
	return l.asList().RemoveAt(index)
}

func (l compactAdapterList) RemoveRange(fromIndex int, toIndex int) {
	l.asList().RemoveRange(fromIndex, toIndex)
}

func (l compactAdapterList) RemoveAll(collection Collection) bool {
	adapter, list := l.adapters()
	if list != nil {
		return list.RemoveAll(collection)
	}
	return adapter != nil && collection.Contains(adapter) && l.Remove(adapter)
}

func (l compactAdapterList) Clear() {
	if adapter, list := l.adapters(); list != nil {
		list.Clear()
	} else if adapter != nil {
		l.Remove(adapter)
	}
}

func (l compactAdapterList) Size() int {
	switch adapter, list := l.adapters(); {
	case list != nil:
		return list.Size()
	case adapter != nil:
		return 1
	default:
		return 0
	}
}

func (l compactAdapterList) Empty() bool { return l.Size() == 0 }

func (l compactAdapterList) IndexOf(element any) int {
	adapter, list := l.adapters()
	if list != nil {
		return list.IndexOf(element)
	}
	if adapter != nil && adapter == element {
		return 0
	}
	return -1
}

func (l compactAdapterList) Contains(element any) bool { return l.IndexOf(element) != -1 }

func (l compactAdapterList) Get(index int) any {
	adapter, list := l.adapters()
	if list != nil {
		return list.Get(index)
	}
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

// ToArray returns the adapters, unchanged by the changes of the list, as notifierAdapterList: the
// only one is the array of its block, which no change writes.
func (l compactAdapterList) ToArray() []any {
	switch a := l.object.adapters.Load(); {
	case a == nil:
		return []any{}
	case a.list == nil:
		return a.single[:]
	default:
		return a.list.ToArray()
	}
}
