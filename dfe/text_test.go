package dfe

import (
	"strings"
	"testing"
)

func TestCleanText(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Panela – 20cm — inox", "Panela - 20cm - inox"},
		{"“Top” e ‘x’", `"Top" e 'x'`},
		{"  linha 1\r\nlinha 2\tfim  ", "linha 1 linha 2 fim"},
		{"a    b", "a b"},
		{"Ação ç ÿ", "Ação ç ÿ"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := cleanText(tt.in); got != tt.want {
			t.Errorf("cleanText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestValidateText(t *testing.T) {
	tests := []struct {
		name string
		mod  func(n *NoteInput, e *Emitter)
		want string
	}{
		{"NatOpChar", func(n *NoteInput, e *Emitter) { n.NatOp = "Venda 😀" }, "natureza da operação: caractere não aceito pela SEFAZ: '😀'"},
		{"NatOpLong", func(n *NoteInput, e *Emitter) { n.NatOp = strings.Repeat("a", 61) }, "natureza da operação com 61 caracteres (máximo 60)"},
		{"EmitterName", func(n *NoteInput, e *Emitter) { e.Name = strings.Repeat("a", 61) }, "emitente: nome com 61 caracteres (máximo 60)"},
		{"EmitterFantasy", func(n *NoteInput, e *Emitter) { e.Fantasy = strings.Repeat("a", 61) }, "emitente: nome fantasia com 61 caracteres (máximo 60)"},
		{"EmitterStreet", func(n *NoteInput, e *Emitter) { e.Address.Street = strings.Repeat("a", 61) }, "emitente: logradouro com 61 caracteres (máximo 60)"},
		{"EmitterCity", func(n *NoteInput, e *Emitter) { e.Address.CityName = "Curitiba\u0080" }, "emitente: município: caractere não aceito pela SEFAZ: '\\u0080'"},
		{"RecipientName", func(n *NoteInput, e *Emitter) { n.Recipient.Name = strings.Repeat("a", 61) }, "destinatário: nome com 61 caracteres (máximo 60)"},
		{"RecipientEmail", func(n *NoteInput, e *Emitter) { n.Recipient.Email = strings.Repeat("a", 50) + "@example.com" }, "destinatário: e-mail com 62 caracteres (máximo 60)"},
		{"RecipientNumber", func(n *NoteInput, e *Emitter) { n.Recipient.Address.Number = strings.Repeat("1", 61) }, "destinatário: número com 61 caracteres (máximo 60)"},
		{"RecipientComplement", func(n *NoteInput, e *Emitter) { n.Recipient.Address.Complement = strings.Repeat("a", 61) }, "destinatário: complemento com 61 caracteres (máximo 60)"},
		{"RecipientDistrict", func(n *NoteInput, e *Emitter) { n.Recipient.Address.District = strings.Repeat("a", 61) }, "destinatário: bairro com 61 caracteres (máximo 60)"},
		{"ItemDescription", func(n *NoteInput, e *Emitter) { n.Items[0].Description = strings.Repeat("a", 130) }, "item 1: descrição com 130 caracteres (máximo 120)"},
		{"ItemCode", func(n *NoteInput, e *Emitter) { n.Items[1].Code = strings.Repeat("a", 61) }, "item 2: código com 61 caracteres (máximo 60)"},
		{"ItemUnit", func(n *NoteInput, e *Emitter) { n.Items[2].Unit = "UNIDADE" }, "item 3: unidade com 7 caracteres (máximo 6)"},
		{"ItemDescriptionChar", func(n *NoteInput, e *Emitter) { n.Items[0].Description = "Panela ✓" }, "item 1: descrição: caractere não aceito pela SEFAZ: '✓'"},
		{"CarrierName", func(n *NoteInput, e *Emitter) { n.Transport.CarrierName = strings.Repeat("a", 61) }, "transporte: nome do transportador com 61 caracteres (máximo 60)"},
		{"PaymentShort", func(n *NoteInput, e *Emitter) { n.Payments[0].Description = "x" }, "pagamento 1: descrição com 1 caractere (mínimo 2)"},
		{"PaymentLong", func(n *NoteInput, e *Emitter) { n.Payments[1].Description = strings.Repeat("a", 61) }, "pagamento 2: descrição com 61 caracteres (máximo 60)"},
		{"Extra", func(n *NoteInput, e *Emitter) { n.Extra = strings.Repeat("a", 5001) }, "informações complementares com 5001 caracteres (máximo 5000)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, e := loadExample(t)
			tt.mod(&n, &e)
			wantProblem(t, Validate(n, e), tt.want)
		})
	}
}

func TestValidateTextCleanedFirst(t *testing.T) {
	n, e := loadExample(t)
	n.Items[0].Description = strings.Repeat("ç", 118) + "\r\n –" // 121 runes before cleaning, 120 after
	n.NatOp = "Venda — “mercadoria”"
	if p := Validate(n, e); p != nil {
		t.Fatalf("problemas: %v", p)
	}
	if n.Items[0].Description[len(n.Items[0].Description)-1] != 0x93 {
		t.Fatal("Validate changed the caller's items")
	}
}

func TestBuildUsesCleanText(t *testing.T) {
	is := exampleIssue(t, Homologation)
	is.Note.Items[0].Description = "Panela – 20cm\r\n  “inox”"
	is.Note.NatOp = "  Venda\tde mercadoria "
	b, err := Build(is)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	for _, want := range []string{"<xProd>Panela - 20cm &#34;inox&#34;</xProd>", "<natOp>Venda de mercadoria</natOp>"} {
		if !strings.Contains(string(b.XML), want) {
			t.Errorf("XML lacks %s", want)
		}
	}
}

func TestBuildRejectsLongRespTecContact(t *testing.T) {
	is := exampleIssue(t, Homologation)
	is.RespTec.Contact = strings.Repeat("a", 61)
	_, err := Build(is)
	if err == nil || !strings.Contains(err.Error(), "responsável técnico: contato com 61 caracteres (máximo 60)") {
		t.Fatalf("err = %v", err)
	}
}
