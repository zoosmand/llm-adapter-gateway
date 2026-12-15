# Go: Pointers, Slices, Shallow Copies and Deep Copies

Study guide — 23 November 2026

Based on our `llm-adapter-gateway` development discussion, Stage 6.31. Additional experiments extend that discussion.

## 1. Structure values and pointers

```go
type Request struct {
    Name string
    Tools []string
}

original := Request{Name: "original", Tools: []string{"bash", "read"}}
p := &original
q := p             // copies the pointer
copied := original // copies the structure
another := *p      // also copies the structure
```

`p` and `q` refer to the same structure. `copied` and `another` are independent structures, but their slice fields initially share the original backing array.

| Operation | C | Go |
|---|---|---|
| Address | `Request *p = &r;` | `p := &r` |
| Pointer copy | `Request *q = p;` | `q := p` |
| Structure copy | `Request c = r;` | `c := r` |
| Dereference and copy | `Request c = *p;` | `c := *p` |
| Field access through pointer | `p->Name` | `p.Name` |

In Go, `p.Name` is equivalent to `(*p).Name`. Ordinary safe Go does not support pointer arithmetic. Memory is managed by the Go runtime.

## 2. Understanding slices

A slice is conceptually a descriptor containing a pointer to an underlying array, a length and a capacity. Its precise memory layout is an implementation detail, not a contract to manipulate with unsafe pointers.

```go
tools := make([]string, 2, 4)
tools[0] = "bash"
tools[1] = "read"
```

```text
 tools descriptor
 +------------+-------+-------+
 | data       | len=2 | cap=4 |
 +-----|------+-------+-------+
       v
       +------+------+------+------+
 array | bash | read |  ""  |  ""  |
       +------+------+------+------+
 index    0      1      2      3
```

Length determines which indices are accessible directly. Capacity determines how far the slice can be extended by reslicing, measured from its starting position. Copying the descriptor does not copy the array.

## 3. Experiment: shallow structure copy

Save as `main.go` in a separate study directory and run `go run main.go`. Each complete program in this guide is independent.

```go
package main

import "fmt"

type Request struct {
    Name string
    Tools []string
}

func main() {
    original := Request{
        Name: "original",
        Tools: []string{"bash", "read"},
    }
    copied := original
    copied.Name = "modified"
    copied.Tools[0] = "write"
    fmt.Println("Original:", original)
    fmt.Println("Copied:  ", copied)
}
```

Expected output:

```text
Original: {original [write read]}
Copied:   {modified [write read]}
```

```text
 original                  copied
 +----------------+        +----------------+
 | Name: original |        | Name: modified |
 | Tools: ptr,len |        | Tools: ptr,len |
 +-------|--------+        +--------|-------+
         +-------------+------------+
                       v
                  [write, read]
```

The two slice descriptors are independent; the backing array is shared. Assigning a string field replaces that field only. Strings themselves are immutable in safe Go.

## 4. Modification versus replacement

Starting from a fresh `copied := original` for each row, with `original.Tools = []string{"bash", "read"}`:

| Operation | Original.Tools | Copied.Tools | Shared array? |
|---|---|---|---|
| No change | `[bash read]` | `[bash read]` | Yes |
| `copied.Tools[0] = "write"` | `[write read]` | `[write read]` | Yes |
| `copied.Tools = copied.Tools[:1]` | `[bash read]` | `[bash]` | Yes |
| `copied.Tools = []string{"edit"}` | `[bash read]` | `[edit]` | No |
| `copied.Tools = append(copied.Tools, "edit")` | `[bash read]` | `[bash read edit]` | No, because initial capacity is 2 |

Reslicing changes a descriptor, not necessarily the array. A subslice can also change the starting position and capacity, e.g. `s[1:]`.

## 5. Experiment: append within capacity

```go
package main

import "fmt"

type Request struct { Tools []string }

func main() {
    original := Request{Tools: make([]string, 2, 4)}
    original.Tools[0] = "bash"
    original.Tools[1] = "read"
    copied := original
    copied.Tools = append(copied.Tools, "write")
    fmt.Println("Original:", original.Tools)
    fmt.Println("Copied:", copied.Tools)
    fmt.Println("Original length:", len(original.Tools))
    fmt.Println("Copied length:", len(copied.Tools))
    fmt.Println("Original extended:", original.Tools[:3])
    fmt.Printf("First element addresses: %p %p\n", &original.Tools[0], &copied.Tools[0])
}
```

Expected output (addresses vary):

```text
Original: [bash read]
Copied: [bash read write]
Original length: 2
Copied length: 3
Original extended: [bash read write]
```

Both printed addresses are equal. The original length remains two, but the third element of the shared array has been written.

### Experiment: competing appends

Add these lines after the previous append:

```go
original.Tools = append(original.Tools, "edit")
fmt.Println(original.Tools)
fmt.Println(copied.Tools)
```

Both now print `[bash read edit]`. The second append overwrites the same array slot. This is possible even without concurrency.

### Experiment: append beyond capacity

Change `make([]string, 2, 4)` to `make([]string, 2, 2)` and remove the `original.Tools[:3]` expression (which would panic). Now append allocates a new array for the copied slice, and the first element addresses differ. Do not rely on a particular growth factor: the exact new capacity is not guaranteed.

## 6. Full slice expressions

The expression `s[low:high:max]` sets length to `high-low` and capacity to `max-low`.

```go
s := make([]string, 2, 4)
s[0], s[1] = "bash", "read"
c := s[:len(s):len(s)] // len=2, cap=2
c = append(c, "edit") // must allocate a new backing array
```

This controls append aliasing, but is NOT a deep copy. Before append, `c[0] = "write"` still changes `s[0]`.

## 7. Ordinary arrays versus slices

```go
type Request struct { Tools [2]string }
original := Request{Tools: [2]string{"bash", "read"}}
copied := original
copied.Tools[0] = "write"
fmt.Println(original.Tools) // [bash read]
fmt.Println(copied.Tools)   // [write read]
```

Arrays contain their elements directly. Copying an array copies its elements. If those elements contain slices, maps or pointers, their referenced data may still be shared.

## 8. Experiment: passing slices to functions

Go passes arguments by value, including pointers and slice descriptors.

```go
package main

import "fmt"

func modify(s []int) { s[0] = 99 }
func grow(s []int) { s = append(s, 42) }
func growAndReturn(s []int) []int { return append(s, 42) }

func main() {
    s := make([]int, 2, 4)
    s[0], s[1] = 1, 2
    modify(s)
    fmt.Println(s) // [99 2]
    grow(s)
    fmt.Println(s) // [99 2], caller length unchanged
    fmt.Println(s[:3]) // [99 2 42], shared array changed
    s = growAndReturn(s)
    fmt.Println(s) // [99 2 42]
}
```

Returning the updated slice is idiomatic. A pointer to a slice is also possible when a function intentionally changes the caller's descriptor, but is usually unnecessary for append operations.

## 9. Independent copies and deep copies

For a slice of strings or integers, cloning the backing array is sufficient to isolate element modifications.

```go
import "slices"

copied := original
copied.Tools = slices.Clone(original.Tools)
```

Alternatively, use `make` and `copy` (the latter copies at most the smaller of source and destination lengths):

```go
copied.Tools = make([]string, len(original.Tools))
copy(copied.Tools, original.Tools)
```

`slices.Clone` requires Go 1.21 or newer. It preserves nil slices. The make/copy example turns a nil slice into a non-nil empty slice.

Cloning is shallow at the element level. For `[][]byte`, `[]*T` or structures containing mutable references, clone the nested data as needed. There is no universal built-in deep-copy operation for arbitrary Go objects.

## 10. Application to llm-adapter-gateway

Our gateway structure:

```go
type ChatCompletionRequest struct {
    Model string `json:"model"`
    Tools []Tool `json:"tools"`
    ToolChoice json.RawMessage `json:"tool_choice"`
    Stream bool `json:"stream"`
}
```

`json.RawMessage` has underlying type `[]byte`. Our Stage 6.31.3 unit test uses:

```go
testRequest := *request
testRequest.ToolChoice = json.RawMessage(tt.toolChoice)
err := validateCandidate(candidate, &testRequest)
```

Dereferencing `request` copies the structure. Replacing `ToolChoice` changes the copied descriptor, not the original bytes. The `Tools` backing array is shared and is only read during validation. That makes a shallow copy sufficient for this test.

In contrast, changing `testRequest.Tools[0].Function.Name` would modify the original tool definition. Changing `testRequest.ToolChoice[0]` before replacing the slice would modify shared bytes too.

If independent mutable request data is needed, an illustrative clone for our current structure is:

```go
func cloneRequest(src *ChatCompletionRequest) *ChatCompletionRequest {
    if src == nil { return nil }
    dst := *src
    dst.ToolChoice = slices.Clone(src.ToolChoice)
    dst.Tools = slices.Clone(src.Tools)
    for i := range dst.Tools {
        dst.Tools[i].Function.Parameters = slices.Clone(src.Tools[i].Function.Parameters)
    }
    return &dst
}
```

This covers the mutable slice fields in the structure discussed in our gateway session. If new maps, pointers or slices are introduced, revisit the clone. This is a study example, not a proposed production change; a shallow copy remains appropriate in our current test.

## 11. Debugger exercises

Use a separate Go study directory, set breakpoints before and after assignments, and inspect using VS Code with Delve.

1. Observe `original` and `copied` immediately after structure assignment.
2. Compare `len` and `cap` before and after reslicing and append.
3. For nonempty slices, compare `&original.Tools[0]` and `&copied.Tools[0]` (or print them with `%p`).
4. Repeat with spare capacity and exhausted capacity.
5. Replace a slice field, then modify one of its elements. Compare both structures.
6. Repeat using `slices.Clone`.

Avoid taking element zero's address when length is zero. No unsafe operations are necessary.

## 12. Self-check questions

Predict the output before executing each experiment.

1. Does `b := a` copy a slice's underlying array?
2. Why does appending within capacity not change the original slice's length?
3. Can a resliced copy overwrite an element visible in the original?
4. Does `slices.Clone` isolate the inner arrays of a `[][]byte`?
5. Why is `&testRequest` necessary in the gateway test?
6. What happens if two goroutines mutate the same shared slice element without synchronization?

### Answers

1. No; it copies the descriptor.
2. Each descriptor has its own length.
3. Yes, if the element is in the shared array.
4. No; it clones the outer slice only.
5. `testRequest` is a structure value and `validateCandidate` expects a pointer.
6. Concurrent conflicting unsynchronized accesses can cause a data race. Use appropriate synchronization or independent data; `go test -race ./...` can help detect races exercised by tests (on supported platforms).

## 13. Further reading

These are standard Go reference locations for deeper study (not newly retrieved or verified for this guide):

- [Go specification — slice types](https://go.dev/ref/spec#Slice_types)
- [Go specification — slice expressions](https://go.dev/ref/spec#Slice_expressions)
- [Go specification — append and copy](https://go.dev/ref/spec#Appending_and_copying_slices)
- [Go blog — Go Slices: usage and internals](https://go.dev/blog/slices-intro)
- [Go blog — Arrays, slices (and strings): The mechanics of append](https://go.dev/blog/slices)
- [Standard library — slices.Clone](https://pkg.go.dev/slices#Clone)

## Key rule

A slice descriptor is copied by value, while its underlying array may remain shared. Distinguish modification of a descriptor from modification of its backing array. A shallow structure copy is not the same as copying a pointer, and cloning a slice is not necessarily a recursive deep copy.

The sample programs have expected outputs derived from Go semantics; they have not been executed as part of creating this guide.
