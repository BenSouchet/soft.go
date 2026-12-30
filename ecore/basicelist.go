// *****************************************************************************
// Copyright(c) 2021 MASA Group
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.
//
// *****************************************************************************

package ecore

import "slices"

type listCallBacks interface {
	DidAdd(index int, elem any)

	DidSet(index int, newElem any, oldElem any)

	DidRemove(index int, old any)

	DidClear(oldObjects []any)

	DidMove(newIndex int, movedObject any, oldIndex int)

	DidChange()
}

// basicEList is an array of a dynamic size
type BasicEList struct {
	AbstractEList
	data []any
}

// NewEmptyBasicEList return a new ArrayEList
func NewEmptyBasicEList() *BasicEList {
	a := new(BasicEList)
	a.interfaces = a
	a.data = []any{}
	a.isUnique = false
	return a
}

// NewBasicEList return a new ArrayEList
func NewBasicEList(data []any) *BasicEList {
	a := new(BasicEList)
	a.interfaces = a
	a.data = data
	a.isUnique = false
	return a
}

// NewUniqueBasicEList return a new ArrayEList with isUnique set as true
func NewUniqueBasicEList(data []any) *BasicEList {
	a := new(BasicEList)
	a.interfaces = a
	a.data = data
	a.isUnique = true
	return a
}

func (list *BasicEList) elements() listElements {
	return listElements{&list.data, list.interfaces.(listCallBacks)}
}

// Add a new element to the array
func (list *BasicEList) DoAdd(e any) {
	list.elements().add(e)
}

func (list *BasicEList) DoAddAll(collection Collection) bool {
	return list.elements().addAll(collection)
}

func (list *BasicEList) DoInsert(index int, e any) {
	list.elements().insert(index, e)
}

// DoInsertAll inserts the elements of collection at index. The array of collection is only read:
// appending to it wrote the tail of the list into its spare capacity (audit B10).
func (list *BasicEList) DoInsertAll(index int, collection Collection) bool {
	return list.elements().insertAll(index, collection)
}

func (list *BasicEList) DoMove(oldIndex, newIndex int) any {
	return list.elements().move(oldIndex, newIndex)
}

func (list *BasicEList) DoRemove(index int) any {
	return list.elements().remove(index)
}

func (list *BasicEList) DoRemoveRange(fromIndex int, toIndex int) []any {
	return list.elements().removeRange(fromIndex, toIndex)
}

func (list *BasicEList) DoGet(index int) any {
	return list.data[index]
}

func (list *BasicEList) DoSet(index int, elem any) any {
	return list.elements().set(index, elem)
}

func (list *BasicEList) DoClear() []any {
	return list.elements().clear()
}

// Size count the number of element in the array
func (list *BasicEList) Size() int {
	return len(list.data)
}

func (list *BasicEList) ToArray() []any {
	return list.data
}

func (list *BasicEList) DidAdd(index int, elem any) {

}

func (list *BasicEList) DidSet(index int, newElem any, oldElem any) {

}

func (list *BasicEList) DidRemove(index int, old any) {

}

func (list *BasicEList) DidClear(oldObjects []any) {

}

func (list *BasicEList) DidMove(newIndex int, movedObject any, oldIndex int) {

}

func (list *BasicEList) DidChange() {

}

// listElements is the elements of a list held in a slice, and the callbacks its changes call.
type listElements struct {
	data      *[]any
	callbacks listCallBacks
}

func (l listElements) add(e any) {
	size := len(*l.data)
	*l.data = append(*l.data, e)
	// events
	l.callbacks.DidAdd(size, e)
	l.callbacks.DidChange()
}

func (l listElements) addAll(collection Collection) bool {
	data := collection.ToArray()
	size := len(*l.data)
	*l.data = append(*l.data, data...)
	// events
	for i, element := range data {
		l.callbacks.DidAdd(size+i, element)
	}
	l.callbacks.DidChange()
	return len(data) != 0
}

func (l listElements) insert(index int, e any) {
	*l.data = append(*l.data, nil)
	copy((*l.data)[index+1:], (*l.data)[index:])
	(*l.data)[index] = e
	// events
	l.callbacks.DidAdd(index, e)
	l.callbacks.DidChange()
}

func (l listElements) insertAll(index int, collection Collection) bool {
	data := collection.ToArray()
	*l.data = slices.Insert(*l.data, index, data...)
	// events: data may share the array the insertion shifted (the list itself or a view of it),
	// the inserted elements are read from the list
	for i, element := range (*l.data)[index : index+len(data)] {
		l.callbacks.DidAdd(i+index, element)
	}
	l.callbacks.DidChange()
	return len(data) != 0
}

func (l listElements) move(oldIndex, newIndex int) any {
	object := (*l.data)[oldIndex]
	if oldIndex != newIndex {
		if newIndex < oldIndex {
			copy((*l.data)[newIndex+1:], (*l.data)[newIndex:oldIndex])
		} else {
			copy((*l.data)[oldIndex:], (*l.data)[oldIndex+1:newIndex+1])
		}
		(*l.data)[newIndex] = object

		// events
		l.callbacks.DidMove(newIndex, object, oldIndex)
		l.callbacks.DidChange()
	}
	return object
}

func (l listElements) remove(index int) any {
	// retrieve removed object
	object := (*l.data)[index]

	// remove index
	copy((*l.data)[index:], (*l.data)[index+1:])
	(*l.data)[len(*l.data)-1] = nil
	*l.data = (*l.data)[:len(*l.data)-1]

	// events
	l.callbacks.DidRemove(index, object)
	l.callbacks.DidChange()
	return object
}

func (l listElements) removeRange(fromIndex int, toIndex int) []any {
	// backup old objects
	objects := append([]any{}, (*l.data)[fromIndex:toIndex]...)
	// remove range, clearing the freed tail: the removed objects are no longer reachable
	*l.data = slices.Delete(*l.data, fromIndex, toIndex)
	// events
	for i := toIndex - 1; i >= fromIndex; i-- {
		l.callbacks.DidRemove(i, objects[i-fromIndex])
	}
	l.callbacks.DidChange()
	return objects
}

func (l listElements) set(index int, elem any) any {
	old := (*l.data)[index]
	(*l.data)[index] = elem
	// events
	l.callbacks.DidSet(index, elem, old)
	l.callbacks.DidChange()
	return old
}

func (l listElements) clear() []any {
	oldData := *l.data
	*l.data = make([]any, 0)

	// events
	l.callbacks.DidClear(oldData)
	l.callbacks.DidChange()
	return oldData
}
