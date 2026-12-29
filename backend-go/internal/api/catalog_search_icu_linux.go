//go:build cgo && linux

package api

/*
#cgo LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

typedef struct UBreakIterator UBreakIterator;
typedef UBreakIterator* (*break_open_fn)(int32_t, const char*, const uint16_t*, int32_t, int32_t*);
typedef int32_t (*break_position_fn)(UBreakIterator*);
typedef void (*break_close_fn)(UBreakIterator*);
typedef struct UCollator UCollator;
typedef UCollator* (*coll_open_fn)(const char*, int32_t*);
typedef void (*coll_close_fn)(UCollator*);
typedef int32_t (*coll_compare_fn)(const UCollator*, const char*, int32_t, const char*, int32_t, int32_t*);

static break_open_fn break_open;
static break_position_fn break_next;
static break_close_fn break_close;
static coll_open_fn coll_open;
static coll_close_fn coll_close;
static coll_compare_fn coll_compare;

static void* icu_symbol(void* library, const char* name, int major) {
	char symbol[64];
	snprintf(symbol, sizeof(symbol), "%s_%d", name, major);
	return dlsym(library, symbol);
}

static int load_catalog_icu(void) {
	// ICU's iterator and collation symbols are version-suffixed on Linux.
	// Runtime images provide the shared library. Resolve the suffix from its
	// SONAME so builds don't need a particular ICU development package.
	for (int major = 99; major >= 60; --major) {
		char soname[32];
		snprintf(soname, sizeof(soname), "libicuuc.so.%d", major);
		void* library = dlopen(soname, RTLD_LOCAL | RTLD_LAZY);
		if (!library) continue;
		break_open = (break_open_fn)icu_symbol(library, "ubrk_open", major);
		break_next = (break_position_fn)icu_symbol(library, "ubrk_next", major);
		break_close = (break_close_fn)icu_symbol(library, "ubrk_close", major);
		if (break_open && break_next && break_close) {
			snprintf(soname, sizeof(soname), "libicui18n.so.%d", major);
			void* collator = dlopen(soname, RTLD_LOCAL | RTLD_LAZY);
			if (collator) {
				coll_open = (coll_open_fn)icu_symbol(collator, "ucol_open", major);
				coll_close = (coll_close_fn)icu_symbol(collator, "ucol_close", major);
				coll_compare = (coll_compare_fn)icu_symbol(collator, "ucol_strcollUTF8", major);
			}
			return 1;
		}
		dlclose(library);
	}
	return 0;
}

static int32_t chinese_word_breaks(const uint16_t* text, int32_t length, int32_t* ends) {
	int32_t error = 0;
	// UBRK_WORD == 1; positive UErrorCode values are errors.
	UBreakIterator* iterator = break_open(1, "zh-CN", text, length, &error);
	if (!iterator) return 0;
	int32_t count = 0;
	if (error <= 0) {
		for (int32_t end; (end = break_next(iterator)) >= 0;) ends[count++] = end;
	}
	break_close(iterator);
	return count;
}

static UCollator* open_catalog_collator(const char* locale) {
	if (!coll_open || !coll_close || !coll_compare) return NULL;
	int32_t error = 0;
	return coll_open(locale, &error);
}

static void close_catalog_collator(UCollator* collator) {
	coll_close(collator);
}

static int32_t compare_catalog_strings(UCollator* collator, const char* a, int32_t a_len, const char* b, int32_t b_len) {
	int32_t error = 0;
	return coll_compare(collator, a, a_len, b, b_len, &error);
}
*/
import "C"

import (
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"
)

var catalogICUAvailable = sync.OnceValue(func() bool { return C.load_catalog_icu() != 0 })

func catalogWordBreaks(chunk string) []string {
	if !catalogICUAvailable() {
		return nil
	}
	text := utf16.Encode([]rune(chunk))
	ends := make([]C.int32_t, len(text))
	n := C.chinese_word_breaks((*C.uint16_t)(&text[0]), C.int32_t(len(text)), &ends[0])
	if n == 0 {
		return nil
	}
	parts := make([]string, 0, n)
	start := 0
	for _, end := range ends[:n] {
		parts = append(parts, string(utf16.Decode(text[start:end])))
		start = int(end)
	}
	return parts
}

func catalogNativeCollator(locale string) (compare func(string, string) int, close func()) {
	if !catalogICUAvailable() {
		return nil, nil
	}
	name := C.CString(locale)
	defer C.free(unsafe.Pointer(name))
	collator := C.open_catalog_collator(name)
	if collator == nil {
		return nil, nil
	}
	return func(a, b string) int {
		if a == "" || b == "" {
			return strings.Compare(a, b)
		}
		return int(C.compare_catalog_strings(collator,
			(*C.char)(unsafe.Pointer(unsafe.StringData(a))), C.int32_t(len(a)),
			(*C.char)(unsafe.Pointer(unsafe.StringData(b))), C.int32_t(len(b))))
	}, func() { C.close_catalog_collator(collator) }
}
