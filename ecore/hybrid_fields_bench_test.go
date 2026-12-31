package ecore

import (
	"fmt"
	"testing"
)

// hybridBenchSink keeps the values read by the benchmarks.
var hybridBenchSink any

// benchHybridObject returns an object with a store whose name, count, items and ref are read.
func benchHybridObject() *hybridTestObject {
	o := newHybridTestObject(newHybridTestStore())
	o.SetName("a name of the heap")
	o.SetCount(1 << 20)
	o.SetRef(newHybridTestObject(nil))
	o.GetItems()
	return o
}

// BenchmarkHybridFields_Read measures the reads of published fields: typed, and reflective as the
// root of an object with a store does (Layout.Value).
func BenchmarkHybridFields_Read(b *testing.B) {
	o := benchHybridObject()
	b.Run("typed", func(b *testing.B) {
		b.ReportAllocs()
		n := 0
		for b.Loop() {
			n += len(o.GetName())
		}
		_ = n
	})
	for id, name := range []string{"string", "int", "list", "reference"} {
		b.Run("reflective/"+name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				hybridBenchSink, _ = hybridTestLayout.Value(o, id)
			}
		})
	}
}

// BenchmarkHybridFields_Load measures the first read of a value and of a list, by the typed getter
// of an object whose fields were dropped.
func BenchmarkHybridFields_Load(b *testing.B) {
	o := benchHybridObject()
	b.Run("value", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			hybridTestLayout.ClearAll(o)
			o.GetName()
		}
	})
	b.Run("list", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			hybridTestLayout.ClearAll(o)
			o.GetItems()
		}
	})
	for _, keeps := range []bool{true, false} {
		b.Run(fmt.Sprintf("value/keeps=%t", keeps), func(b *testing.B) {
			root := &keepingHybridRoot{hybridTestObject: o, keeps: keeps}
			b.ReportAllocs()
			for b.Loop() {
				hybridTestLayout.ClearAll(o)
				hybridTestNameField.Get(root, o.fields.Ref())
			}
		})
	}
	b.Run("second value", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			hybridTestLayout.ClearAll(o)
			o.GetName()
			o.GetCount()
		}
	})
}

// BenchmarkHybridFields_Replace measures the publication of a value set in a field published
// already, which copies the block, of an object whose other fields are published too.
func BenchmarkHybridFields_Replace(b *testing.B) {
	names := []any{"a", "b"}
	for _, published := range []int{1, 4} {
		b.Run(fmt.Sprint(published), func(b *testing.B) {
			o := benchHybridObject()
			if published == 1 {
				hybridTestLayout.ClearAll(o)
				o.GetName()
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				hybridTestLayout.Replace(o, hybridTestName, names[i&1])
				i++
			}
		})
	}
}
