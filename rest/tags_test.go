package rest

import (
	"reflect"
	"slices"
	"testing"
)

func TestParseTag(t *testing.T) {
	tests := []struct {
		tag  reflect.StructTag
		want []tagPair
		err  bool
	}{
		{``, nil, false},
		{`fields:"__all__"`, []tagPair{{"fields", "__all__"}}, false},
		{`  fields:"a,b"   exclude:"c" `, []tagPair{{"fields", "a,b"}, {"exclude", "c"}}, false},
		{`action:"Publish" methods:"post"`, []tagPair{{"action", "Publish"}, {"methods", "post"}}, false},
		{`name:"say \"hi\""`, []tagPair{{"name", `say "hi"`}}, false},
		{`fields:""`, []tagPair{{"fields", ""}}, false},
		{`fields`, nil, true},
		{`fields:title`, nil, true},
		{`fields:"title`, nil, true},
		{`:"title"`, nil, true},
		{`fields:"a"exclude:"b"`, []tagPair{{"fields", "a"}, {"exclude", "b"}}, false},
	}
	for _, tt := range tests {
		got, err := parseTag(tt.tag)
		if (err != nil) != tt.err || !slices.Equal(got, tt.want) {
			t.Errorf("parseTag(%s) = %v, %v; want %v, error %v", tt.tag, got, err, tt.want, tt.err)
		}
	}
}

func TestSplitList(t *testing.T) {
	if got := splitList(" title, price ,,category, "); !slices.Equal(got, []string{"title", "price", "category"}) {
		t.Errorf("splitList = %q; want title, price, category", got)
	}
	if got := splitList(""); got != nil {
		t.Errorf("splitList(\"\") = %q; want nil", got)
	}
}

// Tags with mistakes in their keys.

type fielsSerializer struct {
	ModelSerializer[Product] `fiels:"title" colour:"red" exclude:"body" exclude:"slug"`
}

type emptyFieldsSerializer struct {
	ModelSerializer[Product] `fields:""`
}

type lookupFeildViewSet struct {
	ModelViewSet[Product] `lookup_feild:"slug" serializer_class:"ProductSerializer"`
}

type pointerSerializerClass struct {
	ModelViewSet[Product]
	SerializerClass *productFieldsSerializer
}

type typoTagViewSet struct {
	ModelViewSet[Product]
	SerializerClass fielsSerializer
}

func TestTagProblems(t *testing.T) {
	got := handlerError(t, func(r *Router) {
		r.Register("fiels", &typoTagViewSet{})
		r.Register("empty", Resource[Product]())
		r.Register("feild", &lookupFeildViewSet{})
		r.Register("pointer", &pointerSerializerClass{})
	})
	want := `painless: the API is misconfigured:
  fielsSerializer: unknown tag key "fiels"; did you mean fields?
  fielsSerializer: unknown tag key "colour"; the keys are fields, exclude, read_only_fields, write_only_fields
  fielsSerializer: tag key exclude is given twice
  lookupFeildViewSet: unknown tag key "lookup_feild"; did you mean lookup_field?
  lookupFeildViewSet: unknown tag key "serializer_class"; the keys are lookup_field, http_method_names, filterset_fields, search_fields, ordering_fields, ordering
  pointerSerializerClass.SerializerClass: is a pointer, *productFieldsSerializer; declare the serializer type itself, such as SerializerClass productFieldsSerializer`
	if got != want {
		t.Errorf("error\n%s\nwant\n%s", got, want)
	}
	// go vet refuses a malformed tag in a struct, so it is passed here as a
	// value.
	if values, problems := readTag("ProductViewSet", `lookup_field:slug`, viewSetKeys); values != nil || len(problems) != 1 ||
		problems[0].String() != `ProductViewSet: the tag is not written as key:"value" pairs separated by spaces` {
		t.Errorf("readTag of a malformed tag: %v, %v; want the problem", values, problems)
	}
	if _, problems := planFor(&emptyFieldsSerializer{}); len(problems) != 1 ||
		problems[0].String() != "emptyFieldsSerializer: fields is empty; list field names, or use __all__" {
		t.Errorf("problems %v; want fields is empty", problems)
	}
}

// fullyTaggedViewSet uses every viewset tag, valid.
type fullyTaggedViewSet struct {
	ModelViewSet[Product] `lookup_field:"slug" http_method_names:"get,POST" filterset_fields:"category, in_stock" search_fields:"title,body" ordering_fields:"__all__" ordering:"-created_at,title"`
	SerializerClass       productOnlySerializer

	_ Action `action:"Publish" detail:"true" methods:"post"`
}

func (*fullyTaggedViewSet) Publish(*Request) Response { return Response{} }

func TestValidTagsPassTheChecks(t *testing.T) {
	r := NewRouter(Settings{DB: offlineDB(t), Prefix: "/api"})
	r.Register("products", &fullyTaggedViewSet{})
	if _, err := r.Handler(); err != nil {
		t.Fatal(err)
	}
	res := r.routes[0].ep.(*resource[Product])
	want := viewOptions{
		lookupField:     "slug",
		methods:         map[string]bool{"GET": true, "POST": true},
		filtersetFields: []string{"category", "in_stock"},
		searchFields:    []string{"title", "body"},
		orderingAll:     true, // ordering_fields:"__all__"
		ordering:        []string{"-created_at", "title"},
	}
	if !reflect.DeepEqual(res.opts, want) {
		t.Errorf("options %+v; want %+v", res.opts, want)
	}
	if _, ok := res.serializer.(*productOnlySerializer); !ok {
		t.Errorf("serializer %T; want the SerializerClass field's *productOnlySerializer", res.serializer)
	}
	if len(res.actions) != 1 || res.actions[0].name != "publish" || !res.actions[0].detail ||
		!slices.Equal(res.actions[0].methods, []string{"POST"}) {
		t.Errorf("actions %+v; want publish, detail, POST", res.actions)
	}
}

// baseViewSet is a user's own base type, whose tag and action the viewsets
// embedding it get.
type baseViewSet struct {
	ModelViewSet[Product] `lookup_field:"slug"`

	_ Action `action:"Ping" detail:"true"`
}

func (v *baseViewSet) Ping(r *Request) Response {
	return Response{Data: map[string]any{"title": v.GetObject(r).Title, "kwargs": r.Kwargs}}
}

type derivedViewSet struct{ baseViewSet }

func TestTagsOfABaseViewSet(t *testing.T) {
	fx := newFixture(t)
	r := NewRouter(Settings{DB: fx.db, Prefix: "/api"})
	r.Register("products", &derivedViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	fx.h = h
	if _, err := fx.db.Exec(t.Context(), "UPDATE shop_product SET slug = 'desk-lamp' WHERE id = $1",
		newProduct(t, fx.db, "Desk Lamp", fx.lamps).ID); err != nil {
		t.Fatal(err)
	}
	expect(t, fx.do("GET", "/api/products/desk-lamp/ping/", ""), 200, `{"title": "Desk Lamp", "kwargs": {"slug": "desk-lamp"}}`)
}
