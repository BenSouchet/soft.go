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
	"math/bits"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

// HybridRoot is the root of the hybrid classes, as soft.gen generates them with the property
// hybridFields: store-backed classes whose getters read typed fields, a cache of the values of
// the store. The descriptors of the fields (Value, List) and the Layout of a class ask it what
// depends on how it keeps its values. HybridEObjectImpl is the root over EStoreEObjectImpl; other
// roots, such as the objects of a view, implement the same methods.
//
// A root may also implement EKeepsValues() bool: while it returns false, the typed getters of its
// single-valued features read the store each time and publish nothing. Its lists are kept.
type HybridRoot interface {
	// EHybridBase returns the address of the root in its object: the levels of the fields of the
	// classes find their blocks at their offsets from it.
	EHybridBase() unsafe.Pointer
	// ELoadFeature returns the value of the single-valued feature featureID, feature, for its
	// typed getter, which publishes it: the value of the store, the default value of the feature
	// when it has none, a proxy resolved.
	ELoadFeature(featureID int, feature EStructuralFeature) any
	// ELoadList returns the list of the many-valued feature featureID for its typed getter. It may be
	// called by several readers at once; the lists but the one published are dropped: a root gives
	// lists it can lose.
	ELoadList(featureID int) EList
	// ESetField sets the plain feature featureID to value for its typed setter.
	ESetField(featureID int, value any)
	// ESetsUnchanged reports whether setting a feature to its current value changes nothing, so
	// that the typed setter skips it.
	ESetsUnchanged() bool
	// EBaseGetFromID, EBaseSetFromID and EBaseIsSetFromID are the reflective methods of the root
	// without the typed fields: those of the features the fields do not hold.
	EBaseGetFromID(featureID int, resolve bool) any
	EBaseSetFromID(featureID int, value any)
	EBaseIsSetFromID(featureID int) bool
}

// valueKeeper is implemented by a root whose fields may keep no value (HybridRoot).
type valueKeeper interface {
	EKeepsValues() bool
}

// LayoutProvider is implemented by the hybrid classes: ELayout returns the Layout of the typed
// fields of the class, nil for a class without field.
type LayoutProvider interface {
	ELayout() *Layout
}

// FieldsHeader is the header of a block of typed fields of at most 32 fields, its first field: a
// bit per field, claimed by the one writing it, then published. One word: the published bits in
// its low half, the claimed bits in its high half. The claimed bit of a 32nd field seals the block
// of a level of fewer fields (Level.seal).
//
// A published field keeps its claimed bit when it was given to the object, as a list or by
// Layout.Give, and loses it when it is a copy of what the object or its store holds elsewhere, or
// the default value of an unset feature.
//
// A block of more than 32 fields, up to 64, has a WideFieldsHeader instead: the published bits
// take the whole word, and the claimed bits a word of their own. The published bits being the
// first word in both, reading them (has, publish) does not depend on the header; claiming
// (Level.claim) and the whole mask (Level.published, Level.init) do.
type FieldsHeader struct {
	word atomic.Uint64
}

// WideFieldsHeader is the header of a block of more than 32 typed fields, up to 64: see
// FieldsHeader.
type WideFieldsHeader struct {
	FieldsHeader
	claimed atomic.Uint64
}

// compactFields is the number of fields of a block with a FieldsHeader.
const compactFields = 32

func (h *FieldsHeader) has(bit uint64) bool { return h.word.Load()&bit != 0 }

func (h *FieldsHeader) publish(bit uint64) { h.word.Or(bit) }

// init writes the word of the header of a block nobody else holds yet: plainly, without the cost of
// an atomic store, as the block itself is published by one.
func (h *FieldsHeader) init(word uint64) { *(*uint64)(unsafe.Pointer(&h.word)) = word }

// wide returns the WideFieldsHeader of h, the header of a block of a wide level.
func (h *FieldsHeader) wide() *WideFieldsHeader { return (*WideFieldsHeader)(unsafe.Pointer(h)) }

// BlockRef holds the block of the typed fields of a class of a hybrid object, a struct whose first
// field is a FieldsHeader, by its header. A published field is never written again: a change
// replaces the block, so that a reader holding it reads the values that were current when it took
// it.
type BlockRef struct {
	p atomic.Pointer[FieldsHeader]
}

// block returns the block a load publishes in: taken before the read, so that a value read
// before the fields are dropped is not published after. It is always one r held: a value that
// nothing else holds would be lost in another.
func (r *BlockRef) block(l *Level) *FieldsHeader {
	for {
		if b := r.p.Load(); b != nil {
			return b
		}
		if b := l.newBlock(); r.p.CompareAndSwap(nil, b) {
			return b
		}
	}
}

// clear drops the block.
func (r *BlockRef) clear() {
	if r.p.Load() != nil {
		r.p.Store(nil)
	}
}

// replace replaces the block by a copy without the fields of clear, set by set when not nil. The
// block is sealed first: a field published in it meanwhile is in the copy. A load that read the store
// before the change publishes nothing, or, in a block that is not sealed, in the replaced one.
func (r *BlockRef) replace(l *Level, clear uint64, set func(*FieldsHeader)) {
	for {
		b := r.p.Load()
		if b == nil && set == nil {
			return
		}
		l.seal(b)
		next := l.without(b, clear)
		if set != nil {
			set(next)
		} else if l.published(next) == 0 {
			next = nil
		}
		if r.p.CompareAndSwap(b, next) {
			return
		}
	}
}

// Fields holds the block B of the typed fields of a class of a hybrid object: the typed view of
// a BlockRef, which the generated getters read.
type Fields[B any] struct {
	ref BlockRef
}

// Published returns the block if the field of bit is published in it, nil otherwise.
func (f *Fields[B]) Published(bit uint64) *B {
	if h := f.ref.p.Load(); h != nil && h.has(bit) {
		return (*B)(unsafe.Pointer(h))
	}
	return nil
}

// Ref returns the block reference of f, which the descriptors of its fields use.
func (f *Fields[B]) Ref() *BlockRef { return &f.ref }

// FieldFlags describe a field.
type FieldFlags uint8

const (
	// Reference marks the field of a reference: the reflective read resolving proxies reads it,
	// and a proxy set to it is not published.
	Reference FieldFlags = 1 << iota
	// Plain marks the field of a single-valued feature that is neither a containment nor
	// bidirectional: its typed setter, and ESetFromID, set it without the reflective lookups.
	Plain
	// Nillable marks the field of a pointer type: its nil value is read as an untyped nil.
	Nillable
	// list marks the field of a many-valued feature.
	list
)

// field is a typed field of a class, whatever its type: what the reflective methods of
// the hybrid root use.
type field interface {
	info() *fieldInfo
	// valueOf returns the value of the field, loaded if it is not published.
	valueOf(o HybridRoot, r *BlockRef) any
	// setOf sets the field to value with its typed setter, false if value is not of its type.
	setOf(o HybridRoot, r *BlockRef, value any) bool
	// replaceOf publishes value, just set to the feature, in the field.
	replaceOf(r *BlockRef, value any)
	// giveOf gives the field value, false if the field cannot hold it alone.
	giveOf(r *BlockRef, value any) bool
	// read returns the value of the field published in b.
	read(b *FieldsHeader) any
	// copy copies the field from src to dst.
	copy(dst, src *FieldsHeader)
}

// fieldInfo is what all fields have.
type fieldInfo struct {
	level  *Level
	id     int     // the feature ID in the class
	bit    uint64  // the bit of the field in its block
	index  int     // the index of the field in its level
	offset uintptr // the offset of the field in the block
	flags  FieldFlags
	field  field // the field itself
	// typ is the type word of the interfaces that point to the field (boxed), nil for none.
	typ unsafe.Pointer
}

func (i *fieldInfo) info() *fieldInfo { return i }

// value returns the value of the field in r, loaded if it is not published.
func (i *fieldInfo) value(o HybridRoot, r *BlockRef) any {
	if i.typ != nil {
		if b := r.p.Load(); b != nil && b.has(i.bit) {
			return i.boxed(b)
		}
	}
	return i.field.valueOf(o, r)
}

// boxed returns the value of the field published in b. The interface points to the field itself,
// which is never written again, rather than to a copy: it allocates nothing, and keeps the block
// alive.
func (i *fieldInfo) boxed(b *FieldsHeader) (value any) {
	*(*eface)(unsafe.Pointer(&value)) = eface{typ: i.typ, data: unsafe.Add(unsafe.Pointer(b), i.offset)}
	return value
}

// eface is the layout of an interface value without method.
type eface struct {
	typ, data unsafe.Pointer
}

// indirectType returns the type word of the interfaces holding a T, if their data word points to the
// value: the one of the zero value is then not nil. It returns nil for a T held in the data word
// itself, as a pointer, and for an interface.
func indirectType[T any]() unsafe.Pointer {
	var zero T
	value := any(zero)
	if e := (*eface)(unsafe.Pointer(&value)); e.data != nil {
		return e.typ
	}
	return nil
}

// at returns the field of the block of header h.
func at[T any](h *FieldsHeader, offset uintptr) *T {
	return (*T)(unsafe.Add(unsafe.Pointer(h), offset))
}

// Level is the typed fields of one class of a hybrid object, in a block: a struct whose first
// field is a FieldsHeader, held by a Fields at offset from the hybrid root of the object (HybridRoot.EHybridBase).
type Level struct {
	class    func() EClass
	offset   uintptr
	newBlock func() *FieldsHeader
	fields   []field
	features func() []EStructuralFeature
	// wide is set for a block with a WideFieldsHeader, of up to 64 fields, rather than a
	// FieldsHeader, of up to 32.
	wide bool
	// sealed is the bit of the word of a FieldsHeader that seals the block (seal), 0 for a level of
	// 32 fields or more, whose blocks have no bit left for it, and which is given no value then.
	sealed uint64
}

// NewLevel returns the level of the typed fields of class, in a block B held by a Fields at offset
// from the hybrid root of the objects of the class. B must have as its first field a FieldsHeader,
// for up to 32 fields, or a WideFieldsHeader, for up to 64.
func NewLevel[B any](class func() EClass, offset uintptr) *Level {
	t := reflect.TypeFor[B]()
	if t.Kind() != reflect.Struct || t.NumField() == 0 ||
		t.Field(0).Type != reflect.TypeFor[FieldsHeader]() && t.Field(0).Type != reflect.TypeFor[WideFieldsHeader]() {
		panic(fmt.Sprintf("ecore: %v does not have FieldsHeader or WideFieldsHeader as its first field", t))
	}
	l := &Level{class: class, offset: offset, newBlock: func() *FieldsHeader { return (*FieldsHeader)(unsafe.Pointer(new(B))) },
		wide: t.Field(0).Type == reflect.TypeFor[WideFieldsHeader]()}
	l.features = sync.OnceValue(func() []EStructuralFeature {
		c := l.class()
		features := make([]EStructuralFeature, len(l.fields))
		for i, f := range l.fields {
			features[i] = c.GetEStructuralFeature(f.info().id)
		}
		return features
	})
	return l
}

// refOf returns the block reference of the level in the object of o.
func (l *Level) refOf(o HybridRoot) *BlockRef {
	return (*BlockRef)(unsafe.Add(o.EHybridBase(), l.offset))
}

func (l *Level) add(f field, i *fieldInfo) {
	if i.index != len(l.fields) || i.index >= 64 {
		panic(fmt.Sprintf("ecore: field %d of a level registered as bit %d", len(l.fields), i.index))
	}
	if !l.wide && i.index >= compactFields {
		panic(fmt.Sprintf("ecore: field %d of a level with a FieldsHeader, of at most %d fields: a WideFieldsHeader holds up to 64", i.index, compactFields))
	}
	i.field = f
	l.fields = append(l.fields, f)
	l.sealed = 0
	if !l.wide && len(l.fields) < compactFields {
		l.sealed = 1 << (2*compactFields - 1)
	}
}

// claim claims the field of bit of block b for its caller, which writes it then publishes it, and
// calls nothing in between: seal and await wait for it. It returns false when the field is claimed
// already, or b sealed.
func (l *Level) claim(b *FieldsHeader, bit uint64) bool {
	if l.wide {
		return b.wide().claimed.Or(bit)&bit == 0
	}
	for {
		word := b.word.Load()
		if word&(bit|bit<<compactFields|l.sealed) != 0 {
			return false
		}
		if b.word.CompareAndSwap(word, word|bit<<compactFields) {
			return true
		}
	}
}

// seal seals b, and returns once the fields claimed in it are published: b holds its final values.
// It is sealed before it is read for a copy, so that no value published in it is lost by the copy: a
// writer finding it sealed publishes in the block that replaces it. The block of a level of 32
// fields or more is not sealed: it may lose one, loaded again from the object.
func (l *Level) seal(b *FieldsHeader) {
	if l.sealed == 0 || b == nil {
		return
	}
	for word := b.word.Or(l.sealed); word>>compactFields&^word&(l.sealed>>compactFields-1) != 0; word = b.word.Load() {
		runtime.Gosched()
	}
}

// await returns true once the field of bit, which claim refused, is published, as soon as it is
// written; false when it is not claimed, but b sealed.
func (l *Level) await(b *FieldsHeader, bit uint64) bool {
	for {
		word := b.word.Load()
		if word&bit != 0 {
			return true
		}
		if l.sealed != 0 && word&(bit<<compactFields) == 0 {
			return false
		}
		runtime.Gosched()
	}
}

// published returns the bits of the fields published in block b.
func (l *Level) published(b *FieldsHeader) uint64 {
	if l.wide {
		return b.word.Load()
	}
	return b.word.Load() & (1<<compactFields - 1)
}

// publishLoaded publishes the field of bit claimed in block b, as a copy of a value held elsewhere.
func (l *Level) publishLoaded(b *FieldsHeader, bit uint64) {
	if l.wide {
		b.publish(bit)
		return
	}
	b.word.Add(bit - bit<<compactFields)
}

// mark publishes the field of bit in block b, which nobody else holds yet, given or loaded.
func (l *Level) mark(b *FieldsHeader, bit uint64, given bool) {
	word := b.word.Load() | bit
	if l.wide {
		b.wide().claimed.Store(word)
	} else if given {
		word |= bit << compactFields
	}
	b.init(word)
}

// given reports whether the field of bit is published in block b as given to the object.
func (l *Level) given(b *FieldsHeader, bit uint64) bool {
	bits := bit | bit<<compactFields
	return l.sealed != 0 && b.word.Load()&bits == bits
}

// without returns a new block holding the published fields of b but those of clear, given or loaded
// as in b: a field is read only once published, never written again then. An empty block for a nil
// one.
func (l *Level) without(b *FieldsHeader, clear uint64) *FieldsHeader {
	next := l.newBlock()
	if b == nil {
		return next
	}
	word := b.word.Load() &^ clear
	mask := word
	if l.wide {
		next.wide().claimed.Store(mask)
	} else {
		mask &= 1<<compactFields - 1
		word &= mask | mask<<compactFields
	}
	for m := mask; m != 0; m &= m - 1 {
		l.fields[bits.TrailingZeros64(m)].copy(next, b)
	}
	next.init(word)
	return next
}

// ValueField is the typed field of a single-valued feature of a comparable type T.
type ValueField[T comparable] struct {
	fieldInfo
	// unsettable caches whether the feature is unsettable (isUnsettable), read by each typed set
	// of the value the field has: unsettableUnknown until the first one.
	unsettable atomic.Uint32
}

const (
	unsettableUnknown uint32 = iota
	unsettableNo
	unsettableYes
)

// isUnsettable reports whether the feature of the field is unsettable, read once from the feature:
// the features of a generated class, which have typed fields, do not change.
func (d *ValueField[T]) isUnsettable() bool {
	switch d.unsettable.Load() {
	case unsettableNo:
		return false
	case unsettableYes:
		return true
	}
	unsettable := d.level.features()[d.index].IsUnsettable()
	if unsettable {
		d.unsettable.Store(unsettableYes)
	} else {
		d.unsettable.Store(unsettableNo)
	}
	return unsettable
}

// Value registers the field of the single-valued feature id at bit in l, at offset in the block.
func Value[T comparable](l *Level, id int, bit int, offset uintptr, flags FieldFlags) *ValueField[T] {
	f := &ValueField[T]{fieldInfo: fieldInfo{level: l, id: id, bit: 1 << bit, index: bit, offset: offset, flags: flags, typ: indirectType[T]()}}
	l.add(f, &f.fieldInfo)
	return f
}

func (d *ValueField[T]) copy(dst, src *FieldsHeader) {
	*at[T](dst, d.offset) = *at[T](src, d.offset)
}

// isProxy reports whether value is a proxy object.
func isProxy(value any) bool {
	object, _ := value.(EObject)
	return object != nil && object.EIsProxy()
}

// Load reads the value of the field from the store and publishes it in r: the cold path of the
// typed getter, and of the getter of a reference whose published object is a proxy.
//
// A reference is resolved at each read, as by the reflective read of EMF: a proxy, which did not
// resolve, is not published, and is resolved again by the next read. A published object may
// become a proxy after it was published, as an object of an unloaded resource, or one a decoder
// gives its proxy URI after setting it: its field is replaced by the object resolved.
//
// A root that keeps no value publishes none, and is given no block for it.
func (d *ValueField[T]) Load(o HybridRoot, r *BlockRef) T {
	if keeper, ok := o.(valueKeeper); ok && !keeper.EKeepsValues() {
		value, _ := o.ELoadFeature(d.id, d.level.features()[d.index]).(T)
		return value
	}
	b := r.block(d.level)
	reference := d.flags&Reference != 0
	published := reference && b.has(d.bit)
	var old T
	if published {
		old = *at[T](b, d.offset)
	}
	loaded := o.ELoadFeature(d.id, d.level.features()[d.index])
	value, _ := loaded.(T)
	if reference && isProxy(loaded) {
		return value
	}
	if d.level.claim(b, d.bit) {
		*at[T](b, d.offset) = value
		d.level.publishLoaded(b, d.bit)
	} else if published && isProxy(old) {
		d.swap(r, old, value)
	}
	return value
}

// swap replaces old by value in the field, unless it holds another value: one set since old was
// read, which the load has resolved, is not lost.
func (d *ValueField[T]) swap(r *BlockRef, old, value T) {
	for {
		b := r.p.Load()
		if b == nil || !b.has(d.bit) || *at[T](b, d.offset) != old {
			return
		}
		d.level.seal(b)
		next := d.level.without(b, 0)
		*at[T](next, d.offset) = value
		if r.p.CompareAndSwap(b, next) {
			return
		}
	}
}

// Get returns the value of the field, loaded if it is not published, or if it is a reference
// whose object became a proxy.
func (d *ValueField[T]) Get(o HybridRoot, r *BlockRef) T {
	if b := r.p.Load(); b != nil && b.has(d.bit) {
		value := *at[T](b, d.offset)
		if d.flags&Reference == 0 || !isProxy(value) {
			return value
		}
	}
	return d.Load(o, r)
}

// Set sets the feature to value: nothing when the published value is value, the object has a
// store and nothing is notified, unless the feature is unsettable; else through the store without
// the reflective lookups. The published value of an unset feature is its default value (Load):
// setting an unsettable feature to it sets it (audit E08).
func (d *ValueField[T]) Set(o HybridRoot, r *BlockRef, value T) {
	if b := r.p.Load(); b != nil && b.has(d.bit) && *at[T](b, d.offset) == value && o.ESetsUnchanged() &&
		!d.isUnsettable() {
		return
	}
	o.ESetField(d.id, value)
}

func (d *ValueField[T]) valueOf(o HybridRoot, r *BlockRef) any {
	value := d.Get(o, r)
	if d.flags&Nillable != 0 {
		var zero T
		if value == zero {
			return nil
		}
	}
	return value
}

func (d *ValueField[T]) setOf(o HybridRoot, r *BlockRef, value any) bool {
	typed, ok := value.(T)
	if !ok {
		return false
	}
	d.Set(o, r, typed)
	return true
}

// publishable returns value as the field publishes it, false if it does not: a value of another
// type, a proxy.
func (d *ValueField[T]) publishable(value any) (T, bool) {
	typed, ok := value.(T)
	if ok && d.flags&Reference != 0 {
		object, _ := value.(EObject)
		ok = object != nil && !object.EIsProxy()
	}
	return typed, ok
}

func (d *ValueField[T]) replaceOf(r *BlockRef, value any) {
	typed, ok := d.publishable(value)
	if !ok {
		r.replace(d.level, d.bit, nil)
		return
	}
	// a field nobody claimed is written in place: a load that read the store before the set
	// fails to claim it, and returns its value without publishing it
	if b := r.p.Load(); b != nil && d.level.claim(b, d.bit) {
		*at[T](b, d.offset) = typed
		d.level.publishLoaded(b, d.bit)
		return
	}
	r.replace(d.level, d.bit, func(b *FieldsHeader) {
		*at[T](b, d.offset) = typed
		d.level.mark(b, d.bit, false)
	})
}

func (d *ValueField[T]) giveOf(r *BlockRef, value any) bool {
	typed, ok := d.publishable(value)
	if !ok || d.level.sealed == 0 {
		return false
	}
	if b := r.block(d.level); d.level.claim(b, d.bit) {
		*at[T](b, d.offset) = typed
		b.publish(d.bit)
		return true
	}
	r.replace(d.level, d.bit, func(b *FieldsHeader) {
		*at[T](b, d.offset) = typed
		d.level.mark(b, d.bit, true)
	})
	return true
}

func (d *ValueField[T]) read(b *FieldsHeader) any { return *at[T](b, d.offset) }

// ListField is the typed field of a many-valued feature: its list, kept by the changes of the
// values, as it reads the current revision of the object.
type ListField struct {
	fieldInfo
}

// List registers the field of the many-valued feature id at bit in l, at offset in the block.
func List(l *Level, id int, bit int, offset uintptr) *ListField {
	f := &ListField{fieldInfo{level: l, id: id, bit: 1 << bit, index: bit, offset: offset, flags: list}}
	l.add(f, &f.fieldInfo)
	return f
}

func (d *ListField) copy(dst, src *FieldsHeader) {
	*at[EList](dst, d.offset) = *at[EList](src, d.offset)
}

// Load returns the list of the feature, made once per block: the cold path of the typed getter.
// Every reader gets the same list.
//
// The list is made before its field is claimed: nothing is called between a claim and its
// publication, so that a field claimed is published at once, whatever the store does, a load that
// panics included. A list made while another reader published its own, or while the block was
// sealed, is dropped.
func (d *ListField) Load(o HybridRoot, r *BlockRef) EList {
	for {
		b := r.block(d.level)
		list := o.ELoadList(d.id)
		if d.level.claim(b, d.bit) {
			*at[EList](b, d.offset) = list
			b.publish(d.bit)
			return list
		}
		if d.level.await(b, d.bit) {
			return *at[EList](b, d.offset)
		}
		// sealed: wait for the block that replaces it, a list made meanwhile would be dropped too
		for r.p.Load() == b {
			runtime.Gosched()
		}
	}
}

// Get returns the list of the feature.
func (d *ListField) Get(o HybridRoot, r *BlockRef) EList {
	if b := r.p.Load(); b != nil && b.has(d.bit) {
		return *at[EList](b, d.offset)
	}
	return d.Load(o, r)
}

func (d *ListField) valueOf(o HybridRoot, r *BlockRef) any { return d.Get(o, r) }

func (d *ListField) setOf(HybridRoot, *BlockRef, any) bool { return false }

func (d *ListField) replaceOf(*BlockRef, any) {}

func (d *ListField) giveOf(*BlockRef, any) bool { return false }

func (d *ListField) read(b *FieldsHeader) any { return *at[EList](b, d.offset) }

// Layout is the typed fields of a hybrid class: its levels, its own and those of the classes it
// extends, and its fields by feature ID.
type Layout struct {
	levels []*Level
	mu     sync.Mutex
	byID   atomic.Pointer[[]*fieldInfo]
}

// NewLayout returns the layout of a class whose own fields are level, extending the class of
// parent (nil for none).
func NewLayout(parent *Layout, level *Level) *Layout {
	l := &Layout{}
	if parent != nil {
		l.levels = append(l.levels, parent.levels...)
	}
	l.levels = append(l.levels, level)
	return l
}

// index builds the fields by feature ID, at first use: the fields register themselves in the
// levels after the layout is made.
func (l *Layout) index() []*fieldInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	if byID := l.byID.Load(); byID != nil {
		return *byID
	}
	var byID []*fieldInfo
	for _, level := range l.levels {
		for _, f := range level.fields {
			i := f.info()
			if i.id >= len(byID) {
				byID = append(byID, make([]*fieldInfo, i.id+1-len(byID))...)
			}
			byID[i.id] = i
		}
	}
	l.byID.Store(&byID)
	return byID
}

// field returns the field of featureID, nil for none.
func (l *Layout) field(featureID int) *fieldInfo {
	if l == nil {
		return nil
	}
	var byID []*fieldInfo
	if p := l.byID.Load(); p != nil {
		byID = *p
	} else {
		byID = l.index()
	}
	if featureID < 0 || featureID >= len(byID) {
		return nil
	}
	return byID[featureID]
}

// clearAll drops the blocks of o.
func (l *Layout) clearAll(o HybridRoot) {
	if l == nil {
		return
	}
	for _, level := range l.levels {
		level.refOf(o).clear()
	}
}

// clearFeatures drops the fields of the single-valued features of featureIDs of o.
func (l *Layout) clearFeatures(o HybridRoot, featureIDs []int) {
	if l == nil {
		return
	}
	for _, level := range l.levels {
		var bits uint64
		for _, featureID := range featureIDs {
			if f := l.field(featureID); f != nil && f.level == level && f.flags&list == 0 {
				bits |= f.bit
			}
		}
		if bits != 0 {
			level.refOf(o).replace(level, bits, nil)
		}
	}
}

// fieldOf returns the typed field of featureID and its block reference in o, nil for none.
func (l *Layout) fieldOf(o HybridRoot, featureID int) (*fieldInfo, *BlockRef) {
	if f := l.field(featureID); f != nil {
		return f, f.level.refOf(o)
	}
	return nil, nil
}

// EGetFromID returns the value of the feature featureID of o: the one of its typed field, for a
// feature held by one (a reference or a list only when resolving), else the reflective read of
// soft.go: the list that does not resolve its proxies for a list of references (audit E12).
func (l *Layout) EGetFromID(o HybridRoot, featureID int, resolve bool) any {
	if f, r := l.fieldOf(o, featureID); f != nil && (resolve || f.flags&(Reference|list) == 0) {
		return f.value(o, r)
	}
	return o.EBaseGetFromID(featureID, resolve)
}

// ESetFromID sets the feature featureID of o to value with its typed setter, for a plain feature
// given a value of its type, else with the reflective write of soft.go.
func (l *Layout) ESetFromID(o HybridRoot, featureID int, value any) {
	if f, r := l.fieldOf(o, featureID); f != nil && f.flags&Plain != 0 && f.field.setOf(o, r, value) {
		return
	}
	o.EBaseSetFromID(featureID, value)
}

// EIsSetFromID reports whether the feature featureID of o is set: the list of a typed field when
// it is not empty, without asking the store, a value given to its field, else what soft.go answers.
func (l *Layout) EIsSetFromID(o HybridRoot, featureID int) bool {
	if f, r := l.fieldOf(o, featureID); f != nil {
		if f.flags&list != 0 {
			return !f.field.(*ListField).Get(o, r).Empty()
		}
		if b := r.p.Load(); b != nil && f.level.given(b, f.bit) {
			return true
		}
	}
	return o.EBaseIsSetFromID(featureID)
}

// Value returns the value of the feature featureID of o held by a typed field, loaded if it is not
// published, and false when no field holds it.
func (l *Layout) Value(o HybridRoot, featureID int) (any, bool) {
	if f, r := l.fieldOf(o, featureID); f != nil {
		return f.value(o, r), true
	}
	return nil, false
}

// Replace publishes value, just set to the feature featureID of o, in its typed field: the next
// read does not go back to the store.
func (l *Layout) Replace(o HybridRoot, featureID int, value any) {
	if f, r := l.fieldOf(o, featureID); f != nil {
		f.field.replaceOf(r, value)
	}
}

// Give gives the feature featureID of o value, which its typed field holds alone from then on: a root
// whose object has no store needs no other place for it. It returns false, and does nothing, when no
// field holds value alone: nil, an unresolved proxy, a value of another type than the field, or a
// field of a class of 32 fields or more. The root keeps such a value itself, then calls Replace.
//
// What drops the fields (ClearAll, ClearFeatures) drops the values given.
func (l *Layout) Give(o HybridRoot, featureID int, value any) bool {
	f, r := l.fieldOf(o, featureID)
	return f != nil && f.field.giveOf(r, value)
}

// Given returns the value given to the feature featureID of o (Give), or its list once a getter made
// it, nil for none: it loads nothing. isList tells a many-valued feature whose list, made or not, its
// typed field holds alone, as a value given.
func (l *Layout) Given(o HybridRoot, featureID int) (value any, isList bool) {
	f, r := l.fieldOf(o, featureID)
	if f == nil {
		return nil, false
	}
	b := r.p.Load()
	if b == nil || !f.level.given(b, f.bit) {
		return nil, f.flags&list != 0 && f.level.sealed != 0
	}
	isList = f.flags&list != 0
	if f.typ != nil {
		return f.boxed(b), isList
	}
	return f.field.read(b), isList
}

// ClearAll drops the typed fields of o.
func (l *Layout) ClearAll(o HybridRoot) { l.clearAll(o) }

// ClearFeatures drops the typed fields of the single-valued features of featureIDs of o.
func (l *Layout) ClearFeatures(o HybridRoot, featureIDs []int) { l.clearFeatures(o, featureIDs) }
