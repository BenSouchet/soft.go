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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loggingTestAdapter logs what happens to it.
type loggingTestAdapter struct {
	name string
	log  *[]string
}

func (a *loggingTestAdapter) NotifyChanged(n ENotification) {
	*a.log = append(*a.log, fmt.Sprint(a.name, " ", n.GetEventType(), " ", n.GetPosition()))
}
func (a *loggingTestAdapter) GetTarget() ENotifier { return nil }
func (a *loggingTestAdapter) SetTarget(t ENotifier) {
	*a.log = append(*a.log, fmt.Sprint(a.name, " target ", t != nil))
}
func (a *loggingTestAdapter) UnSetTarget(t ENotifier) {
	*a.log = append(*a.log, fmt.Sprint(a.name, " no target ", t != nil))
}

// The adapters of a compact store object, its only one or several, behave as the list of an
// object that always has one.
func TestCompactAdapterList_AsNotifierAdapterList(t *testing.T) {
	var log []string
	a, b, c := &loggingTestAdapter{"a", &log}, &loggingTestAdapter{"b", &log}, &loggingTestAdapter{"c", &log}
	two := NewImmutableEList([]any{b, c})
	add := func(adapters ...any) func(l EList) any {
		return func(l EList) any {
			for _, adapter := range adapters {
				l.Add(adapter)
			}
			return nil
		}
	}
	changes := map[string]func(l EList) any{
		"add":           add(b),
		"add all":       func(l EList) any { return l.AddAll(two) },
		"insert":        func(l EList) any { return l.Insert(0, b) },
		"insert all":    func(l EList) any { return l.InsertAll(0, two) },
		"remove a":      func(l EList) any { return l.Remove(a) },
		"remove b":      func(l EList) any { return l.Remove(b) },
		"remove all":    func(l EList) any { return l.RemoveAll(NewImmutableEList([]any{a, c})) },
		"remove others": func(l EList) any { return l.RemoveAll(two) },
		"clear":         func(l EList) any { l.Clear(); return nil },
		"remove at 0":   func(l EList) any { return l.RemoveAt(0) },
		"remove range":  func(l EList) any { l.RemoveRange(0, 1); return nil },
		"set":           func(l EList) any { return l.Set(0, c) },
		"move":          func(l EList) any { return l.Move(0, 0) },
		"get out":       func(l EList) any { return l.Get(3) },
	}
	for before, first := range map[string]func(l EList) any{"none": add(), "one": add(a), "two": add(a, b)} {
		for name, change := range changes {
			t.Run(before+", "+name, func(t *testing.T) {
				run := func(o EObject) (got []any) {
					log = nil
					l := o.EAdapters()
					first(l)
					func() {
						defer func() {
							if r := recover(); r != nil {
								got = append(got, "panic", r)
							}
						}()
						got = append(got, change(l))
					}()
					o.ENotify(NewNotificationByFeatureID(o, SET, 0, nil, nil, 7))
					var all []any
					for e := range l.All() {
						all = append(all, e)
					}
					return append(got, all, append([]any{}, l.ToArray()...), l.Size(), l.Empty(), l.IndexOf(a), l.IndexOf(b),
						l.Contains(c), l.Contains(nil), o.(ENotifierInternal).EBasicHasAdapters(), log)
				}
				assert.Equal(t, run(NewDynamicEObjectImpl()), run(newTestCompactEStoreEObject(nil)))
			})
		}
	}
}

// An adapter costs its object one block: no list is made while it is the only one, nor by a read.
func TestCompactAdapterList_Allocations(t *testing.T) {
	var log []string
	a := &loggingTestAdapter{"a", &log}
	o := newTestCompactEStoreEObject(nil)
	assert.Zero(t, testing.AllocsPerRun(10, func() { _ = o.EAdapters().Empty() }))
	assert.Nil(t, o.EBasicAdapters(), "a read creates nothing")
	o.EAdapters().Add(a)
	assert.Nil(t, o.adapters.Load().list)
	assert.Equal(t, []any{a}, o.EBasicAdapters().ToArray())
}

// silentTestAdapter is an adapter that does nothing of what it is notified.
type silentTestAdapter struct{ AbstractEAdapter }

func (*silentTestAdapter) NotifyChanged(ENotification) {}

// A set notified to the only adapter of an object allocates nothing for it: as many blocks as one
// notified to two adapters, whose list gives its data.
func TestCompactAdapterList_NotificationAllocations(t *testing.T) {
	m := newReadBenchModel()
	set := func(adapters int) float64 {
		o := newTestCompactEStoreEObject(nil)
		o.SetEClass(m.class)
		for range adapters {
			o.EAdapters().Add(new(silentTestAdapter))
		}
		require.Zero(t, testing.AllocsPerRun(10, func() { _ = o.EAdapters().ToArray() }))
		var value any = "value"
		return testing.AllocsPerRun(100, func() { o.ESet(m.attributes[0], value) })
	}
	assert.Equal(t, set(2), set(1))
}
