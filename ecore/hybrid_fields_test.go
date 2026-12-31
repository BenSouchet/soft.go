// *****************************************************************************
// Copyright(c) 2026 MASA Group
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.
//
// *****************************************************************************

package ecore

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// compactTestFields is a block of 32 fields, the most a FieldsHeader holds.
type compactTestFields struct {
	FieldsHeader
	v [32]int
}

// wideTestFields is a block of 64 fields, the most a WideFieldsHeader holds.
type wideTestFields struct {
	WideFieldsHeader
	v [64]int
}

// newTestLevel returns a level of block B with n int fields, the field i at v[i].
func newTestLevel[B any](n int, offsetOfV uintptr) *Level {
	l := NewLevel[B](hybridTestClass, 0)
	for i := range n {
		Value[int](l, i, i, offsetOfV+uintptr(i)*unsafe.Sizeof(int(0)), Plain)
	}
	return l
}

func TestFieldsHeader_Sizes(t *testing.T) {
	assert.Equal(t, uintptr(8), unsafe.Sizeof(FieldsHeader{}))
	assert.Equal(t, uintptr(16), unsafe.Sizeof(WideFieldsHeader{}))
	assert.False(t, NewLevel[compactTestFields](hybridTestClass, 0).wide)
	assert.True(t, NewLevel[wideTestFields](hybridTestClass, 0).wide)
}

// A level with a FieldsHeader holds 32 fields; the 33rd needs a WideFieldsHeader.
func TestLevel_CompactHeaderLimit(t *testing.T) {
	type blockOf33 struct {
		FieldsHeader
		v [33]int
	}
	assert.NotPanics(t, func() { newTestLevel[compactTestFields](32, unsafe.Offsetof(compactTestFields{}.v)) })
	assert.Panics(t, func() { newTestLevel[blockOf33](33, unsafe.Offsetof(blockOf33{}.v)) })
	assert.NotPanics(t, func() { newTestLevel[wideTestFields](64, unsafe.Offsetof(wideTestFields{}.v)) })
}

// testHeaderBits checks claim, publish, published and init on a block of l, whose last field has
// bit last.
func testHeaderBits(t *testing.T, l *Level, last uint64) {
	t.Helper()
	b := l.newBlock()
	for _, bit := range []uint64{1, last} {
		assert.True(t, l.claim(b, bit), "first claim")
		assert.False(t, l.claim(b, bit), "claimed already")
		assert.False(t, b.has(bit), "claimed, not published")
		assert.Zero(t, l.published(b)&bit, "a claim is not published")
		b.publish(bit)
		assert.True(t, b.has(bit))
	}
	assert.Equal(t, 1|last, l.published(b), "the published bits only")

	other := l.newBlock()
	l.mark(other, 1, true)
	l.mark(other, last, false)
	assert.Equal(t, 1|last, l.published(other))
	assert.True(t, other.has(last))
	assert.False(t, l.claim(other, 1), "given")
	assert.False(t, l.claim(other, last), "loaded")

	loaded := l.newBlock()
	require.True(t, l.claim(loaded, last))
	l.publishLoaded(loaded, last)
	assert.Equal(t, last, l.published(loaded))
	assert.False(t, l.claim(loaded, last), "published")
	assert.True(t, l.claim(other, 2), "init claims only its mask")
}

func TestLevel_CompactHeaderBits(t *testing.T) {
	l := newTestLevel[compactTestFields](32, unsafe.Offsetof(compactTestFields{}.v))
	testHeaderBits(t, l, 1<<31)
}

func TestLevel_WideHeaderBits(t *testing.T) {
	l := newTestLevel[wideTestFields](64, unsafe.Offsetof(wideTestFields{}.v))
	testHeaderBits(t, l, 1<<63)
}

// without copies the published fields but those cleared, whatever the header.
func TestLevel_WithoutKeepsTheFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		l    *Level
		last int
	}{
		{"compact", newTestLevel[compactTestFields](32, unsafe.Offsetof(compactTestFields{}.v)), 31},
		{"wide", newTestLevel[wideTestFields](64, unsafe.Offsetof(wideTestFields{}.v)), 63},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := tc.l
			value := func(b *FieldsHeader, i int) *int {
				return at[int](b, l.fields[i].info().offset)
			}
			b := l.newBlock()
			for _, i := range []int{0, 5, tc.last} {
				require.True(t, l.claim(b, 1<<i))
				*value(b, i) = 100 + i
				b.publish(1 << i)
			}
			next := l.without(b, 1<<5)
			assert.Equal(t, uint64(1|1<<tc.last), l.published(next))
			assert.Equal(t, 100, *value(next, 0))
			assert.Equal(t, 100+tc.last, *value(next, tc.last))
			assert.Zero(t, *value(next, 5), "cleared")
			assert.True(t, l.claim(next, 1<<5), "a cleared field can be claimed again")
		})
	}
}

// A level of fewer than 32 fields seals its blocks: a sealed block takes no other field, and seal
// waits for those claimed before.
func TestLevel_Seal(t *testing.T) {
	assert.Zero(t, newTestLevel[compactTestFields](32, unsafe.Offsetof(compactTestFields{}.v)).sealed)
	assert.Zero(t, newTestLevel[wideTestFields](3, unsafe.Offsetof(wideTestFields{}.v)).sealed)
	l := newTestLevel[compactTestFields](31, unsafe.Offsetof(compactTestFields{}.v))
	require.NotZero(t, l.sealed)

	b := l.newBlock()
	require.True(t, l.claim(b, 1<<30))
	sealed := make(chan struct{})
	go func() {
		defer close(sealed)
		l.seal(b)
	}()
	require.Eventually(t, func() bool { return b.word.Load()&l.sealed != 0 }, 5*time.Second, time.Millisecond)
	assert.False(t, l.claim(b, 1<<0), "sealed")
	assert.False(t, l.await(b, 1<<0), "sealed, not claimed")
	select {
	case <-sealed:
		assert.Fail(t, "sealed before the field claimed is published")
	case <-time.After(10 * time.Millisecond):
	}
	b.publish(1 << 30)
	done(t, sealed, "seal waits for a field published")
	assert.Equal(t, uint64(1<<30), l.published(b))
	assert.True(t, l.await(b, 1<<30))
	l.seal(b)
	next := l.without(b, 0)
	assert.Equal(t, uint64(1<<30), l.published(next))
	assert.True(t, l.claim(next, 1<<0), "the copy is not sealed")
}

// A block to publish in is one the object holds, or held, when others make and drop its block
// meanwhile: what is published in another is lost.
func TestBlockRef_BlockIsHeld(t *testing.T) {
	l := newTestLevel[compactTestFields](3, unsafe.Offsetof(compactTestFields{}.v))
	var r BlockRef
	var got [4][]*FieldsHeader
	var makers, dropper sync.WaitGroup
	for i := range got {
		makers.Go(func() {
			for range 20000 {
				got[i] = append(got[i], r.block(l))
			}
		})
	}
	held := map[*FieldsHeader]bool{}
	var stop atomic.Bool
	dropper.Go(func() {
		for !stop.Load() {
			if b := r.p.Load(); b != nil && r.p.CompareAndSwap(b, nil) {
				held[b] = true
			}
		}
	})
	makers.Wait()
	stop.Store(true)
	dropper.Wait()
	held[r.p.Load()] = true
	lost := 0
	for _, blocks := range got {
		for _, b := range blocks {
			if !held[b] {
				lost++
			}
		}
	}
	assert.Zero(t, lost, "blocks the object never held")
}

// The field being written in a block while another field is replaced is in the copy of the block.
func TestBlockRef_ReplaceKeepsTheFieldBeingWritten(t *testing.T) {
	l := newTestLevel[compactTestFields](3, unsafe.Offsetof(compactTestFields{}.v))
	written, replaced := l.fields[0].(*ValueField[int]), l.fields[1].(*ValueField[int])
	var r BlockRef
	b := r.block(l)
	require.True(t, l.claim(b, written.bit))
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		replaced.replaceOf(&r, 1)
		replaced.replaceOf(&r, 2)
	}()
	require.Eventually(t, func() bool { return b.word.Load()&l.sealed != 0 }, 5*time.Second, time.Millisecond)
	assert.Same(t, b, r.p.Load(), "the block is not replaced before its field is published")
	*at[int](b, written.offset) = 7
	b.publish(written.bit)
	done(t, copied, "the copy waits for a field published")
	next := r.p.Load()
	require.Equal(t, written.bit|replaced.bit, l.published(next))
	assert.Equal(t, 7, *at[int](next, written.offset))
	assert.Equal(t, 2, *at[int](next, replaced.offset))
}

// A reference whose object became a proxy, resolved by a getter while it is set to another object,
// holds the object set.
func TestValueField_LoadKeepsTheValueSetMeanwhile(t *testing.T) {
	o := newHybridTestObject(newHybridTestStore())
	proxy, set, resolved := newHybridTestObject(nil), newHybridTestObject(nil), newHybridTestObject(nil)
	root := &stubHybridRoot{hybridTestObject: o}
	root.loadFeature = func(int) any { return resolved }
	field := func() EObject { return o.fields.Published(hybridTestRefField.bit).ref }

	hybridTestLayout.Replace(root, hybridTestRef, proxy)
	proxy.ESetProxyURI(NewURI("file:///a#1"))
	assert.Same(t, resolved, hybridTestRefField.Get(root, o.fields.Ref()))
	assert.Same(t, resolved, field(), "the object resolved replaces the proxy")

	proxy = newHybridTestObject(nil)
	hybridTestLayout.Replace(root, hybridTestRef, proxy)
	proxy.ESetProxyURI(NewURI("file:///a#2"))
	root.loadFeature = func(int) any {
		hybridTestLayout.Replace(root, hybridTestRef, set)
		return resolved
	}
	assert.Same(t, resolved, hybridTestRefField.Get(root, o.fields.Ref()))
	assert.Same(t, set, field(), "the object set meanwhile is kept")
}

// A field tells the value given to its feature from the one loaded, and keeps telling it when
// another field is replaced.
func TestLayout_Given(t *testing.T) {
	root := &stubHybridRoot{hybridTestObject: newHybridTestObject(nil)}
	l, r := hybridTestLayout, root.fields.Ref()
	root.loadFeature = func(id int) any { return []any{"default", 1}[id] }
	made := NewEmptyBasicEList()
	root.loadList = func(int) EList { return made }
	given := func(id int, expected any) {
		t.Helper()
		value, isList := l.Given(root, id)
		assert.Equal(t, id == hybridTestItems, isList)
		assert.Equal(t, expected, value)
	}
	given(99, nil)

	given(hybridTestName, nil)
	given(hybridTestItems, nil)
	assert.Equal(t, "default", hybridTestNameField.Get(root, r))
	given(hybridTestName, nil)
	require.True(t, l.Give(root, hybridTestCount, 5))
	given(hybridTestCount, 5)
	require.True(t, l.Give(root, hybridTestCount, 6))
	given(hybridTestCount, 6)
	given(hybridTestName, nil)
	assert.Equal(t, "default", root.fields.Published(1<<hybridTestName).name, "still published, as loaded")
	require.True(t, l.Give(root, hybridTestName, "default"))
	given(hybridTestName, "default")
	assert.True(t, l.EIsSetFromID(root, hybridTestName))
	assert.Equal(t, 6, hybridTestCountField.Get(root, r))
	assert.Same(t, made, hybridTestItemsField.Get(root, r))
	given(hybridTestItems, made)

	// what the field cannot hold is left to the root, which calls Replace
	proxy := newHybridTestObject(nil)
	proxy.ESetProxyURI(NewURI("file:///a#1"))
	assert.False(t, l.Give(root, hybridTestRef, proxy))
	assert.False(t, l.Give(root, hybridTestCount, "a"))
	assert.False(t, l.Give(root, hybridTestItems, made))
	assert.False(t, l.Give(root, hybridTestCount, nil))
	given(hybridTestCount, 6)
	l.Replace(root, hybridTestCount, nil)
	given(hybridTestCount, nil)
	l.Replace(root, hybridTestCount, 7)
	given(hybridTestCount, nil)
	assert.Equal(t, 7, hybridTestCountField.Get(root, r))
	given(hybridTestName, "default")
	given(hybridTestItems, made)
}

// A class of 32 fields or more is given no value: its blocks are not sealed.
func TestLayout_GiveWithoutSeal(t *testing.T) {
	for name, level := range map[string]*Level{
		"compact": newTestLevel[compactTestFields](32, unsafe.Offsetof(compactTestFields{}.v)),
		"wide":    newTestLevel[wideTestFields](33, unsafe.Offsetof(wideTestFields{}.v)),
	} {
		var r BlockRef
		f := level.fields[31]
		assert.False(t, f.giveOf(&r, 1), name)
		f.replaceOf(&r, 1)
		f.replaceOf(&r, 2)
		assert.False(t, level.given(r.p.Load(), 1<<31), name)
		assert.Equal(t, 2, f.valueOf(nil, &r), name)
	}
}

// The field of a feature unset before it was ever read is published by its first read.
func TestLayout_UnsetFieldIsPublishedAgain(t *testing.T) {
	var loads atomic.Int32
	root := &stubHybridRoot{hybridTestObject: newHybridTestObject(nil)}
	root.loadFeature = func(int) any { loads.Add(1); return 0 }
	require.True(t, hybridTestLayout.Give(root, hybridTestName, "a"))
	hybridTestLayout.Replace(root, hybridTestCount, nil)
	hybridTestCountField.Get(root, root.fields.Ref())
	hybridTestCountField.Get(root, root.fields.Ref())
	assert.Equal(t, int32(1), loads.Load())
}

// A value given while a list of the object is made does not wait for it: the store of the list may
// wait for the lock the writer holds.
func TestLayout_GiveWhileAListIsMade(t *testing.T) {
	making, release := make(chan struct{}), make(chan struct{})
	made := NewEmptyBasicEList()
	root := &stubHybridRoot{hybridTestObject: newHybridTestObject(nil), loadList: func(int) EList {
		if making != nil {
			close(making)
			<-release
			making = nil
		}
		return made
	}}
	require.True(t, hybridTestLayout.Give(root, hybridTestName, "a"))
	read := make(chan struct{})
	started := making
	go func() {
		defer close(read)
		assert.Same(t, made, hybridTestItemsField.Get(root, root.fields.Ref()))
	}()
	<-started
	given := make(chan struct{})
	go func() {
		defer close(given)
		hybridTestLayout.Give(root, hybridTestName, "b")
	}()
	done(t, given, "the writer waits for the list being made")
	close(release)
	done(t, read, "the list is not made")
	assert.Equal(t, "b", hybridTestNameField.Get(root, root.fields.Ref()))
	assert.Same(t, made, root.fields.Published(1<<hybridTestItems).items)
}

// Values given, unset and lists read by several goroutines at once: none is lost.
func TestLayout_ConcurrentGives(t *testing.T) {
	l := hybridTestLayout
	for range 200 {
		root := &stubHybridRoot{hybridTestObject: newHybridTestObject(nil), loadList: func(int) EList { return NewEmptyBasicEList() },
			loadFeature: func(id int) any { return []any{"", 0, nil, nil}[id] }}
		r := root.fields.Ref()
		target := newHybridTestObject(nil)
		var lists [3]EList
		var wg sync.WaitGroup
		wg.Go(func() {
			for i := range 20 {
				l.Give(root, hybridTestCount, i)
				value, _ := l.Given(root, hybridTestCount)
				assert.Equal(t, i, value)
			}
		})
		wg.Go(func() {
			for range 20 {
				l.Give(root, hybridTestName, "a")
				l.Replace(root, hybridTestName, nil)
				value, _ := l.Given(root, hybridTestName)
				assert.Nil(t, value)
				hybridTestNameField.Get(root, r)
			}
		})
		wg.Go(func() { l.Give(root, hybridTestRef, target) })
		for i := range lists {
			wg.Go(func() { lists[i] = hybridTestItemsField.Get(root, r) })
		}
		wg.Wait()
		assert.Equal(t, 19, hybridTestCountField.Get(root, r))
		assert.Empty(t, hybridTestNameField.Get(root, r))
		assert.Same(t, target, hybridTestRefField.Get(root, r))
		for _, list := range lists {
			assert.Same(t, hybridTestItemsField.Get(root, r), list)
		}
	}
}

// boxedSink keeps the values read by TestValueField_ReflectiveReadAllocatesNothing.
var boxedSink any

type (
	boxedTestString string
	boxedTestStruct struct{ a, b int32 }
	boxedTestOne    struct{ p *int }
)

// testBoxed checks the reflective reads of a field published with value, then given other.
func testBoxed[T comparable](t *testing.T, name string, value, other T) {
	t.Run(name, func(t *testing.T) {
		type fields struct {
			FieldsHeader
			_ int8
			v T
		}
		d := Value[T](NewLevel[fields](hybridTestClass, 0), 0, 0, unsafe.Offsetof(fields{}.v), Plain)
		var r BlockRef
		r.block(d.level)
		d.replaceOf(&r, value)
		assert.Zero(t, testing.AllocsPerRun(100, func() { boxedSink = d.value(nil, &r) }))
		read := boxedSink
		assert.Equal(t, any(value), read)
		assert.True(t, read == any(value))
		d.replaceOf(&r, other)
		runtime.GC()
		assert.Equal(t, any(value), read, "a value read is not changed by a set")
		assert.Equal(t, any(other), d.value(nil, &r))
	})
}

// The reflective read of a published field allocates nothing, whatever its type.
func TestValueField_ReflectiveReadAllocatesNothing(t *testing.T) {
	one := 1
	testBoxed(t, "string", "a string of the heap", "b")
	testBoxed(t, "enum", boxedTestString("a"), "b")
	testBoxed(t, "bool", true, false)
	testBoxed(t, "int", 1<<40, 2)
	testBoxed[uint8](t, "uint8", 200, 2)
	testBoxed[int32](t, "int32", 1<<20, 2)
	testBoxed[int64](t, "int64", 1<<40, 2)
	testBoxed[float32](t, "float32", 1.5, 2)
	testBoxed(t, "float64", 1.5, 2)
	testBoxed(t, "complex128", 1i, 2)
	testBoxed(t, "struct", time.Unix(1, 2), time.Time{})
	testBoxed(t, "array", [2]string{"a", "b"}, [2]string{})
	testBoxed(t, "small struct", boxedTestStruct{1, 2}, boxedTestStruct{})
	testBoxed(t, "struct of one pointer", boxedTestOne{&one}, boxedTestOne{})
	testBoxed(t, "pointer", &one, nil)
	testBoxed[EObject](t, "interface", newHybridTestObject(nil), newHybridTestObject(nil))
}

// Of the goroutines claiming a field at once, one only gets it.
func TestLevel_ConcurrentClaims(t *testing.T) {
	for _, tc := range []struct {
		name string
		l    *Level
		bit  uint64
	}{
		{"compact", newTestLevel[compactTestFields](32, unsafe.Offsetof(compactTestFields{}.v)), 1 << 31},
		{"wide", newTestLevel[wideTestFields](64, unsafe.Offsetof(wideTestFields{}.v)), 1 << 63},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 200 {
				b := tc.l.newBlock()
				var won atomic.Int32
				var wg sync.WaitGroup
				for range 8 {
					wg.Go(func() {
						if tc.l.claim(b, tc.bit) {
							won.Add(1)
							b.publish(tc.bit)
						} else {
							assert.True(t, tc.l.await(b, tc.bit))
							assert.True(t, b.has(tc.bit))
						}
					})
				}
				wg.Wait()
				assert.Equal(t, int32(1), won.Load())
				assert.True(t, b.has(tc.bit))
			}
		})
	}
}

// failingSizeStore is a store whose first Size, made by the load of a list, waits for release,
// then panics, as a closed store.
type failingSizeStore struct {
	*hybridTestStore
	calls   atomic.Int32
	loading chan struct{}
	release chan struct{}
}

func (s *failingSizeStore) Size(object EObject, feature EStructuralFeature) int {
	if s.calls.Add(1) == 1 {
		close(s.loading)
		<-s.release
		panic("store closed")
	}
	return s.hybridTestStore.Size(object, feature)
}

// A load of a list that panics leaves its field free: a reader meanwhile and the later ones load it
// again; the fields published before are kept (audit E11).
func TestListField_LoadPanicLeavesTheFieldFree(t *testing.T) {
	store := &failingSizeStore{hybridTestStore: newHybridTestStore(), loading: make(chan struct{}), release: make(chan struct{})}
	o := newHybridTestObject(store)
	o.SetName("a")
	require.Equal(t, "a", o.GetName())

	failed := make(chan any)
	go func() {
		defer func() { failed <- recover() }()
		o.GetItems()
	}()
	<-store.loading
	waited := make(chan EList)
	go func() { waited <- o.GetItems() }()
	close(store.release)
	assert.Equal(t, "store closed", <-failed)

	select {
	case l := <-waited:
		assert.NotNil(t, l)
		assert.Same(t, l, o.GetItems())
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the reader waits for ever for the list of the failed load")
	}
	assert.NotNil(t, o.fields.Published(1<<0), "the name is still published")
}

// stubHybridRoot is an object whose loads of values and lists are given by the test.
type stubHybridRoot struct {
	*hybridTestObject
	loadFeature func(featureID int) any
	loadList    func(featureID int) EList
}

func (s *stubHybridRoot) ELoadFeature(featureID int, _ EStructuralFeature) any {
	return s.loadFeature(featureID)
}

func (s *stubHybridRoot) ELoadList(featureID int) EList { return s.loadList(featureID) }

// keepingHybridRoot is an object which tells whether its fields keep the values they load.
type keepingHybridRoot struct {
	*hybridTestObject
	keeps bool
}

func (k *keepingHybridRoot) EKeepsValues() bool { return k.keeps }

// The getters of an object that keeps no value read its store each time and make no block for it, its
// list is kept, and its values are published once it keeps them.
func TestValueField_LoadOfARootKeepingNothing(t *testing.T) {
	store := newHybridTestStore()
	o := newHybridTestObject(store)
	root := &keepingHybridRoot{hybridTestObject: o}
	name := hybridTestClass().GetEStructuralFeature(hybridTestName)
	for _, value := range []string{"a", "b"} {
		store.Set(o, name, NO_INDEX, value, false)
		assert.Equal(t, value, hybridTestNameField.Get(root, o.fields.Ref()))
		read, ok := hybridTestLayout.Value(root, hybridTestName)
		assert.True(t, ok)
		assert.Equal(t, value, read, "the reflective read")
	}
	assert.Nil(t, o.fields.Ref().p.Load(), "no block")

	list := hybridTestItemsField.Get(root, o.fields.Ref())
	assert.Same(t, list, hybridTestItemsField.Get(root, o.fields.Ref()))
	assert.Equal(t, "b", hybridTestNameField.Get(root, o.fields.Ref()))
	assert.Nil(t, o.fields.Published(hybridTestNameField.bit), "nor in the block of the list")

	root.keeps = true
	assert.Equal(t, "b", hybridTestNameField.Get(root, o.fields.Ref()))
	assert.NotNil(t, o.fields.Published(hybridTestNameField.bit))
}

// done waits for the goroutine that closes c, or fails.
func done(t *testing.T, c <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		require.FailNow(t, message)
	}
}

// A list being made claims nothing: the other readers and the writers do not wait for it, and it is
// dropped when another reader published its own meanwhile.
func TestListField_LoadClaimsNothingWhileMaking(t *testing.T) {
	o := newHybridTestObject(newHybridTestStore())
	making, release := make(chan struct{}), make(chan struct{})
	var loads atomic.Int32
	root := &stubHybridRoot{hybridTestObject: o, loadList: func(int) EList {
		if loads.Add(1) == 1 {
			close(making)
			<-release
		}
		return NewEmptyBasicEList()
	}}
	var first EList
	read := make(chan struct{})
	go func() {
		defer close(read)
		first = hybridTestItemsField.Get(root, o.fields.Ref())
	}()
	<-making

	var second EList
	other := make(chan struct{})
	go func() {
		defer close(other)
		second = hybridTestItemsField.Get(root, o.fields.Ref())
	}()
	done(t, other, "a reader waits for the list another one makes")

	close(release)
	done(t, read, "the first reader does not return")
	assert.Same(t, second, first, "the list published")
	assert.Same(t, second, hybridTestItemsField.Get(root, o.fields.Ref()))
	assert.Equal(t, int32(2), loads.Load())
}

// hybridTestGroupClass is a class with a list of references resolving their proxies.
var hybridTestGroupClass = sync.OnceValue(func() EClass {
	f := GetFactory()
	c := f.CreateEClass()
	c.SetName("Group")
	members := f.CreateEReference()
	members.SetName("members")
	members.SetEType(c)
	members.SetUpperBound(UNBOUNDED_MULTIPLICITY)
	members.SetResolveProxies(true)
	c.GetEStructuralFeatures().Add(members)
	return c
})

// hybridTestGroup is hybridTestGroupClass with the field of its list, relying on the reflective
// methods of HybridEObjectImpl.
type hybridTestGroup struct {
	HybridEObjectImpl
	fields Fields[hybridTestGroupFields]
}

type hybridTestGroupFields struct {
	FieldsHeader
	members EList
}

var (
	hybridTestGroupLevel = NewLevel[hybridTestGroupFields](hybridTestGroupClass,
		unsafe.Offsetof(hybridTestGroup{}.fields)-unsafe.Offsetof(hybridTestGroup{}.HybridEObjectImpl))
	_                     = List(hybridTestGroupLevel, 0, 0, unsafe.Offsetof(hybridTestGroupFields{}.members))
	hybridTestGroupLayout = NewLayout(nil, hybridTestGroupLevel)
)

func (o *hybridTestGroup) ELayout() *Layout { return hybridTestGroupLayout }

// The list of references of a field read without resolving is the list that does not resolve its
// proxies, as AbstractEObject.EGetFromID returns it (audit E12).
func TestLayout_EGetFromIDUnresolvedList(t *testing.T) {
	o := new(hybridTestGroup)
	o.SetInterfaces(o)
	o.Initialize()
	o.SetEClass(hybridTestGroupClass())
	o.SetEStore(newHybridTestStore())
	members := hybridTestGroupClass().GetEStructuralFeature(0)

	resolving := o.EGetResolve(members, true)
	require.IsType(t, &EStoreList{}, resolving)
	unresolved := o.EGetResolve(members, false)
	assert.IsType(t, &unResolvedEStoreList{}, unresolved)
	assert.Equal(t, resolving.(EObjectList).GetUnResolvedList(), unresolved)
}
