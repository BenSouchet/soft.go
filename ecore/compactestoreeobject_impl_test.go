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
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type testCompactEStoreEObject struct {
	CompactEStoreEObjectImpl
	store EStore
}

func newTestCompactEStoreEObject(store EStore) *testCompactEStoreEObject {
	o := &testCompactEStoreEObject{store: store}
	o.SetInterfaces(o)
	o.Initialize()
	return o
}

func (o *testCompactEStoreEObject) GetEStore() EStore {
	return o.store
}

func TestCompactEStoreEObjectImpl_GetAttribute_Transient(t *testing.T) {
	mockClass := NewMockEClass(t)
	mockClass.EXPECT().GetFeatureCount().Return(2).Maybe() // the slots of the cache
	mockAttribute := NewMockEAttribute(t)
	mockStore := NewMockEStore(t)

	o := newTestCompactEStoreEObject(mockStore)
	o.SetEClass(mockClass)

	mockAttribute.EXPECT().IsMany().Return(false).Twice()
	mockAttribute.EXPECT().GetDefaultValue().Return(nil).Once()
	mockAttribute.EXPECT().IsTransient().Return(true).Once()
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Twice()

	assert.Nil(t, o.EGetFromID(0, false))

	mock.AssertExpectationsForObjects(t, mockClass, mockAttribute, mockStore)
}

func TestCompactEStoreEObjectImpl_SetAttribute_Transient(t *testing.T) {
	mockClass := NewMockEClass(t)
	mockClass.EXPECT().GetFeatureCount().Return(2).Maybe() // the slots of the cache
	mockAttribute := NewMockEAttribute(t)
	mockStore := NewMockEStore(t)

	o := newTestCompactEStoreEObject(mockStore)
	o.SetEClass(mockClass)

	mockAttribute.EXPECT().IsMany().Return(false).Once()
	mockAttribute.EXPECT().IsTransient().Return(true).Twice()
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Times(3)
	o.ESetFromID(0, "compact-transient-val")

	mock.AssertExpectationsForObjects(t, mockClass, mockAttribute, mockStore)

	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Once()
	assert.Equal(t, "compact-transient-val", o.EGetFromID(0, false))

	mock.AssertExpectationsForObjects(t, mockClass, mockAttribute, mockStore)
}

func TestCompactEStoreEObjectImpl_GetAttribute_PersistentCaching(t *testing.T) {
	mockClass := NewMockEClass(t)
	mockClass.EXPECT().GetFeatureCount().Return(2).Maybe() // the slots of the cache
	mockAttribute := NewMockEAttribute(t)
	mockStore := NewMockEStore(t)

	o := newTestCompactEStoreEObject(mockStore)
	o.SetEClass(mockClass)

	mockAttribute.EXPECT().IsMany().Return(false).Once()
	mockAttribute.EXPECT().IsTransient().Return(false).Once()
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Twice()
	mockStore.EXPECT().Get(o, mockAttribute, NO_INDEX).Return(999).Once()

	assert.Equal(t, 999, o.EGetFromID(0, false))

	mock.AssertExpectationsForObjects(t, mockClass, mockAttribute, mockStore)

	// Second get: cache hit
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Once()
	assert.Equal(t, 999, o.EGetFromID(0, false))

	mock.AssertExpectationsForObjects(t, mockClass, mockAttribute, mockStore)
}

func TestCompactEStoreEObjectImpl_SetAndUnset(t *testing.T) {
	mockClass := NewMockEClass(t)
	mockClass.EXPECT().GetFeatureCount().Return(2).Maybe() // the slots of the cache
	mockAttribute := NewMockEAttribute(t)
	mockStore := NewMockEStore(t)

	o := newTestCompactEStoreEObject(mockStore)
	o.SetEClass(mockClass)

	mockAttribute.EXPECT().IsMany().Return(false).Once()
	mockAttribute.EXPECT().IsTransient().Return(false).Twice()
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Times(3)
	mockStore.EXPECT().Get(o, mockAttribute, NO_INDEX).Return(nil).Once()
	mockStore.EXPECT().Set(o, mockAttribute, NO_INDEX, "hello", false).Return(nil).Once()

	o.ESetFromID(0, "hello")

	// IsSet
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Once()
	mockAttribute.EXPECT().IsMany().Return(false).Maybe() // a set many feature is checked for emptiness
	// a cached value is set when it is not the default of the attribute
	mockAttribute.EXPECT().IsMany().Return(false).Maybe()
	mockAttribute.EXPECT().IsUnsettable().Return(false).Maybe()
	mockAttribute.EXPECT().GetDefaultValue().Return(nil).Maybe()
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Once()
	assert.True(t, o.EIsSetFromID(0))

	// Unset
	mockAttribute.EXPECT().IsTransient().Return(false).Once()
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Twice()
	mockStore.EXPECT().UnSet(o, mockAttribute).Return().Once()

	o.EUnsetFromID(0)

	// IsSet after unset
	mockAttribute.EXPECT().IsTransient().Return(false).Once()
	mockClass.EXPECT().GetEStructuralFeature(0).Return(mockAttribute).Twice()
	mockStore.EXPECT().IsSet(o, mockAttribute).Return(false).Once()
	assert.False(t, o.EIsSetFromID(0))

	mock.AssertExpectationsForObjects(t, mockClass, mockAttribute, mockStore)
}

func TestCompactEStoreEObjectImpl_Cache_FeatureIDsFrom64(t *testing.T) {
	o := newTestCompactEStoreEObject(newHybridTestStore()) // ClearCache clears the values of an object with a store
	o.setCached(3, "a")
	o.setCached(64, "b")
	o.setCached(70, "c")
	assert.True(t, o.isCached(3))
	assert.True(t, o.isCached(64))
	assert.True(t, o.isCached(70))
	assert.False(t, o.isCached(65))
	assert.Equal(t, "a", o.getCached(3))
	assert.Equal(t, "b", o.getCached(64))
	assert.Equal(t, "c", o.getCached(70))

	o.setCached(70, "d")
	assert.Equal(t, "d", o.getCached(70))

	o.unsetCached(64)
	assert.False(t, o.isCached(64))
	assert.Nil(t, o.getCached(64))
	assert.Equal(t, "d", o.getCached(70))

	o.ClearCache()
	assert.False(t, o.isCached(3))
	assert.False(t, o.isCached(70))
}

func TestCompactEStoreEObjectImpl_SetAttribute_NoStore_FeatureIDFrom64(t *testing.T) {
	// without a store, the cache keeps the values of the object: a feature ID from 64 is kept too
	mockClass := NewMockEClass(t)
	mockClass.EXPECT().GetFeatureCount().Return(2).Maybe() // the slots of the cache
	mockAttribute := NewMockEAttribute(t)
	o := newTestCompactEStoreEObject(nil)
	o.SetEClass(mockClass)

	mockClass.EXPECT().GetEStructuralFeature(70).Return(mockAttribute)
	mockAttribute.EXPECT().IsTransient().Return(false)
	o.EDynamicSet(70, "value")
	assert.Equal(t, "value", o.EDynamicGet(70))
	// a cached value is set when it is not the default of the attribute
	mockAttribute.EXPECT().IsMany().Return(false).Maybe()
	mockAttribute.EXPECT().IsUnsettable().Return(false).Maybe()
	mockAttribute.EXPECT().GetDefaultValue().Return(nil).Maybe()
	assert.True(t, o.EDynamicIsSet(70))
	o.EDynamicUnset(70)
	assert.False(t, o.EDynamicIsSet(70))
}

// The cached values are read without lock while others are set: a reader sees a value set
// before or after, never a partial cache.
func TestCompactEStoreEObjectImpl_Cache_ConcurrentReads(t *testing.T) {
	o := newTestCompactEStoreEObject(nil)
	o.setCached(1, "a")

	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 1000 {
				if o.cachedValue(1) != "a" {
					t.Error("a cached value was not found")
					return
				}
				o.cachedValue(2)
			}
		})
	}
	for i := range 1000 {
		o.setCached(2+i%10, i)
		if i%3 == 0 {
			o.unsetCached(2 + i%10)
		}
	}
	group.Wait()
	assert.Equal(t, "a", o.cachedValue(1))
}

// the resource, the adapters and the proxy URI of a store object are read without lock while its
// resource changes: they shared two words written one after the other, and a reader between the
// writes crashed the process (audit E01)
func TestCompactEStoreEObject_HeaderReadWhileChanged(t *testing.T) {
	o := newTestCompactEStoreEObject(nil)
	o.SetEClass(GetFactory().CreateEClass())
	adapter := &dispatchTestAdapter{calls: &[]string{}}
	o.EAdapters().Add(adapter)
	resource := NewEResourceImpl()
	uri := NewURI("proxy#//x")

	var stop atomic.Bool
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for !stop.Load() {
				if adapters := o.EBasicAdapters(); adapters == nil || adapters.Get(0) != adapter {
					t.Error("adapters lost")
					return
				}
				if r := o.EInternalResource(); r != nil && r != resource {
					t.Error("another resource")
					return
				}
				if u := o.EProxyURI(); u != nil && u != uri {
					t.Error("another proxy URI")
					return
				}
				o.EIsProxy()
				o.EDeliver()
			}
		})
	}
	for deadline := time.Now().Add(200 * time.Millisecond); time.Now().Before(deadline); {
		o.ESetInternalResource(resource)
		o.ESetProxyURI(uri)
		o.ESetInternalResource(nil)
		o.ESetProxyURI(nil)
	}
	stop.Store(true)
	group.Wait()

	o.ESetInternalResource(resource)
	o.ESetProxyURI(uri)
	o.ESetDeliver(false)
	assert.Same(t, resource, o.EInternalResource())
	assert.Equal(t, uri, o.EProxyURI())
	assert.True(t, o.EIsProxy())
	assert.False(t, o.EDeliver())
	assert.True(t, o.EBasicHasAdapters())
	assert.Equal(t, o.EAdapters(), o.EBasicAdapters())
}

// as EMF, an empty adapter list, created by a mere read, is no adapter: no notification is
// required (audit A10)
func TestCompactEStoreEObjectImpl_EBasicHasAdapters(t *testing.T) {
	o := newTestCompactEStoreEObject(NewMockEStore(t))
	assert.False(t, o.EBasicHasAdapters())
	assert.False(t, o.EAdapters().Contains(nil))
	assert.False(t, o.EBasicHasAdapters())

	adapter := NewMockEAdapter(t)
	adapter.EXPECT().SetTarget(o).Once()
	o.EAdapters().Add(adapter)
	assert.True(t, o.EBasicHasAdapters())
	adapter.EXPECT().NotifyChanged(mock.Anything).Once()
	adapter.EXPECT().UnSetTarget(o).Once()
	o.EAdapters().Remove(adapter)
	assert.False(t, o.EBasicHasAdapters())
}

// The class of an object costs it nothing: the objects of a class share the header that holds it,
// whether it was set or is the static one of the object, until they have something else to keep.
func TestCompactEStoreEObject_ClassHeader(t *testing.T) {
	m := newReadBenchModel()
	uri := NewURI("test:///proxy")
	for name, set := range map[string]bool{"set": true, "static": false} {
		t.Run(name, func(t *testing.T) {
			class := GetPackage().GetEObject()
			o, other := newTestCompactEStoreEObject(nil), newTestCompactEStoreEObject(nil)
			if set {
				class = m.class
				o.SetEClass(class)
				other.SetEClass(class)
			}
			require.Same(t, class, o.EClass())
			require.Same(t, class, other.EClass())
			shared := o.header.Load()
			assert.Same(t, shared, other.header.Load())

			o.ESetProxyURI(uri)
			o.ESetDeliver(false)
			assert.Same(t, class, o.EClass())
			assert.Equal(t, uri, o.EProxyURI())
			assert.False(t, other.EIsProxy())
			assert.True(t, other.EDeliver())

			o.ESetProxyURI(nil)
			o.ESetDeliver(true)
			assert.Same(t, shared, o.header.Load())

			o.SetEClass(m.super)
			assert.Same(t, m.super, o.EClass())
			assert.Same(t, class, other.EClass())
			o.SetEClass(nil)
			assert.Same(t, GetPackage().GetEObject(), o.EClass(), "its static class again")
		})
	}
}

func TestCompactEStoreEObject_ClassAllocations(t *testing.T) {
	m := newReadBenchModel()
	objects := make([]testCompactEStoreEObject, 200)
	next := 0
	assert.Zero(t, testing.AllocsPerRun(100, func() {
		o := &objects[next]
		next++
		o.SetInterfaces(o)
		if next%2 == 0 {
			o.SetEClass(m.class)
		}
		_ = o.EClass()
	}))
}

// inlineProbe is an object without class whose EStaticClass, called by its first EClass, tells
// whether a function of its callers was inlined: a frame inlined has no Func.
type inlineProbe struct {
	CompactEStoreEObjectImpl
	function string
	inlined  bool
}

func (p *inlineProbe) EStaticClass() EClass {
	pcs := make([]uintptr, 10)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs)])
	for more := true; more; {
		var frame runtime.Frame
		if frame, more = frames.Next(); strings.HasSuffix(frame.Function, p.function) {
			p.inlined = frame.Func == nil
			return GetPackage().GetEObject()
		}
	}
	panic(p.function + " is not a caller")
}

// callStaticClass is inlined unless the compiler inlines nothing.
func callStaticClass(p *inlineProbe) EClass { return p.EStaticClass() }

// EClass, called by every reflective read and write, is inlined, whose cost is one below the most
// the compiler allows: a field before the header, or a node more, is enough to lose it.
func TestCompactEStoreEObject_EClassIsInlined(t *testing.T) {
	control := &inlineProbe{function: ".callStaticClass"}
	callStaticClass(control)
	info, _ := debug.ReadBuildInfo()
	race := info != nil && slices.Contains(info.Settings, debug.BuildSetting{Key: "-race", Value: "true"})
	if !control.inlined || race || testing.CoverMode() != "" {
		t.Skip("built without inlining, or with more code: the race detector, the coverage")
	}
	p := &inlineProbe{function: ".(*CompactEStoreEObjectImpl).EClass"}
	p.SetInterfaces(p)
	p.EClass()
	assert.True(t, p.inlined, "go build -gcflags=-m=2 ./ecore gives the reason")
}
