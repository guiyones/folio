package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/guiyones/folio/dfe"
	"github.com/guiyones/folio/internal/danfe"
	"github.com/guiyones/folio/internal/emit"
	"github.com/guiyones/folio/internal/httpapi/gen"
)

// msgCancelledWithoutProc is the 409 of the XML and of the PDF of a note
// that is cancelada without nfeProc: the consulta found it cancelled, in an
// answer without the protNFe of the authorization (see emit.Worker).
const msgCancelledWithoutProc = "a SEFAZ não devolveu o XML da autorização desta nota cancelada"

// CreateNFe queues the note. The rules of what can be queued are in
// emit.Queue; here only the request becomes a note.
func (s *server) CreateNFe(ctx context.Context, req gen.CreateNFeRequestObject) (gen.CreateNFeResponseObject, error) {
	a, found, err := s.ownAccount(ctx, req.Id)
	if err != nil || !found {
		return gen.CreateNFe404JSONResponse{NotFoundJSONResponse: notFound("conta")}, err
	}

	conflict := func(msg string) gen.CreateNFeResponseObject {
		return gen.CreateNFe409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errorBody(msg))}
	}
	refused := func(p dfe.Problems) gen.CreateNFeResponseObject {
		return gen.CreateNFe422JSONResponse{Error: "a nota tem problemas", Problems: p}
	}

	n, problems := toNote(*req.Body)
	if problems != nil {
		return refused(problems), nil
	}

	nfe, err := s.Emit.Queue(ctx, a.ID, req.Params.IdempotencyKey, req.Body.Reference, n, s.Now())
	var blocked *emit.BlockedError
	switch {
	case errors.As(err, &problems):
		return refused(problems), nil
	case errors.Is(err, emit.ErrIdemConflict):
		return conflict(emit.ErrIdemConflict.Error()), nil
	case errors.Is(err, emit.ErrNoEmitter):
		return conflict(emit.ErrNoEmitter.Error()), nil
	case errors.Is(err, emit.ErrNoCertificate):
		return conflict(emit.ErrNoCertificate.Error()), nil
	case errors.As(err, &blocked):
		return conflict(blocked.Error()), nil
	case err != nil:
		return nil, fmt.Errorf("createnfe: accountID[%s]: %w", a.ID, err)
	}
	return gen.CreateNFe202JSONResponse(nfeView(nfe)), nil
}

func (s *server) GetNFe(ctx context.Context, req gen.GetNFeRequestObject) (gen.GetNFeResponseObject, error) {
	n, found, err := s.ownNFe(ctx, req.Id, req.NfeId)
	if err != nil || !found {
		return gen.GetNFe404JSONResponse{NotFoundJSONResponse: notFound("nota")}, err
	}
	return gen.GetNFe200JSONResponse(nfeView(n)), nil
}

func (s *server) ListNFe(ctx context.Context, req gen.ListNFeRequestObject) (gen.ListNFeResponseObject, error) {
	a, found, err := s.ownAccount(ctx, req.Id)
	if err != nil || !found {
		return gen.ListNFe404JSONResponse{NotFoundJSONResponse: notFound("conta")}, err
	}

	after, limit := page(req.Params.After, req.Params.Limit)

	nfes, err := s.Emit.After(ctx, a.ID, after, limit)
	if err != nil {
		return nil, fmt.Errorf("listnfe: accountID[%s]: %w", a.ID, err)
	}

	out := gen.NFeList{Items: make([]gen.NFe, 0, len(nfes)), NextAfter: after}
	for _, n := range nfes {
		out.Items = append(out.Items, nfeView(n))
		out.NextAfter = n.Seq
	}
	return gen.ListNFe200JSONResponse(out), nil
}

// GetNFeXML returns the nfeProc, which exists once SEFAZ authorized (or
// denied) the note. A cancellation does not change it, so the answer says
// in a header where the note is now.
func (s *server) GetNFeXML(ctx context.Context, req gen.GetNFeXMLRequestObject) (gen.GetNFeXMLResponseObject, error) {
	n, found, err := s.ownNFe(ctx, req.Id, req.NfeId)
	if err != nil || !found {
		return gen.GetNFeXML404JSONResponse{NotFoundJSONResponse: notFound("nota")}, err
	}
	if len(n.ProcXML) == 0 {
		msg := fmt.Sprintf("a nota ainda não tem o XML autorizado (situação %s)", n.Status)
		if n.Status == emit.StatusCancelled {
			msg = msgCancelledWithoutProc
		}
		return gen.GetNFeXML409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errorBody(msg))}, nil
	}
	status := gen.NFeStatus(n.Status)
	return gen.GetNFeXML200ApplicationxmlResponse{
		Body:          bytes.NewReader(n.ProcXML),
		Headers:       gen.GetNFeXML200ResponseHeaders{XFolioSituacao: &status},
		ContentLength: int64(len(n.ProcXML)),
	}, nil
}

// GetNFePDF draws the DANFE of the note from its nfeProc. Which notes have
// one, and with which mark, is in emit.NFe.DANFECancelled.
func (s *server) GetNFePDF(ctx context.Context, req gen.GetNFePDFRequestObject) (gen.GetNFePDFResponseObject, error) {
	n, found, err := s.ownNFe(ctx, req.Id, req.NfeId)
	if err != nil || !found {
		return gen.GetNFePDF404JSONResponse{NotFoundJSONResponse: notFound("nota")}, err
	}

	cancelled, err := n.DANFECancelled()
	if errors.Is(err, emit.ErrNoDANFE) {
		msg := fmt.Sprintf("%s (situação %s)", emit.ErrNoDANFE, n.Status)
		if n.Status == emit.StatusCancelled && len(n.ProcXML) == 0 {
			msg = msgCancelledWithoutProc
		}
		return gen.GetNFePDF409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errorBody(msg))}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getnfepdf: nfeID[%s]: %w", n.ID, err)
	}

	mark := danfe.NoMark
	if cancelled {
		mark = danfe.Cancelled
	}
	pdf, err := danfe.Render(n.ProcXML, mark)
	if err != nil {
		return nil, fmt.Errorf("getnfepdf: nfeID[%s]: %w", n.ID, err)
	}
	disposition := fmt.Sprintf(`inline; filename="%s.pdf"`, n.Key)
	return gen.GetNFePDF200ApplicationpdfResponse{
		Body:          bytes.NewReader(pdf),
		Headers:       gen.GetNFePDF200ResponseHeaders{ContentDisposition: &disposition},
		ContentLength: int64(len(pdf)),
	}, nil
}

// CancelNFe asks for the cancellation of the note. What can be cancelled,
// and with which justification, is in emit.RequestCancel.
func (s *server) CancelNFe(ctx context.Context, req gen.CancelNFeRequestObject) (gen.CancelNFeResponseObject, error) {
	n, found, err := s.ownNFe(ctx, req.Id, req.NfeId)
	if err != nil || !found {
		return gen.CancelNFe404JSONResponse{NotFoundJSONResponse: notFound("nota")}, err
	}

	n, err = s.Emit.RequestCancel(ctx, n.ID, req.Body.Justification, s.Now())
	switch {
	case errors.Is(err, emit.ErrJustificationLength):
		return gen.CancelNFe422JSONResponse{UnprocessableJSONResponse: gen.UnprocessableJSONResponse(errorBody(emit.ErrJustificationLength.Error()))}, nil
	case errors.Is(err, emit.ErrJustificationChars):
		return gen.CancelNFe422JSONResponse{UnprocessableJSONResponse: gen.UnprocessableJSONResponse(errorBody(emit.ErrJustificationChars.Error()))}, nil
	case errors.Is(err, emit.ErrNotCancellable):
		return gen.CancelNFe409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errorBody(emit.ErrNotCancellable.Error()))}, nil
	case err != nil:
		return nil, fmt.Errorf("cancelnfe: nfeID[%s]: %w", req.NfeId, err)
	}
	return gen.CancelNFe202JSONResponse(nfeView(n)), nil
}

// ListNFeEvents lists the events of the note: the cancellations asked for
// and what SEFAZ said of each.
func (s *server) ListNFeEvents(ctx context.Context, req gen.ListNFeEventsRequestObject) (gen.ListNFeEventsResponseObject, error) {
	n, found, err := s.ownNFe(ctx, req.Id, req.NfeId)
	if err != nil || !found {
		return gen.ListNFeEvents404JSONResponse{NotFoundJSONResponse: notFound("nota")}, err
	}

	events, err := s.Emit.Events(ctx, n.ID)
	if err != nil {
		return nil, fmt.Errorf("listnfeevents: nfeID[%s]: %w", n.ID, err)
	}

	out := gen.NFeEventList{Items: make([]gen.NFeEvent, 0, len(events))}
	for _, e := range events {
		out.Items = append(out.Items, gen.NFeEvent{
			Id:            e.ID.String(),
			Type:          e.Type,
			Status:        gen.NFeEventStatus(e.Status),
			Justification: e.Justification,
			Cstat:         e.CStat,
			Message:       e.Message,
			Protocol:      e.Protocol,
			Attempts:      e.Attempts,
			Stuck:         e.Stuck,
			CreatedAt:     e.CreatedAt,
			UpdatedAt:     e.UpdatedAt,
		})
	}
	return gen.ListNFeEvents200JSONResponse(out), nil
}

// GetNFeEventXML returns the procEventoNFe of a registered event of the
// note, the receipt of the cancellation.
func (s *server) GetNFeEventXML(ctx context.Context, req gen.GetNFeEventXMLRequestObject) (gen.GetNFeEventXMLResponseObject, error) {
	n, found, err := s.ownNFe(ctx, req.Id, req.NfeId)
	if err != nil || !found {
		return gen.GetNFeEventXML404JSONResponse{NotFoundJSONResponse: notFound("nota")}, err
	}
	eventID, err := parseID(req.EventId)
	if err != nil {
		return nil, fmt.Errorf("getnfeeventxml: %w", err)
	}

	events, err := s.Emit.Events(ctx, n.ID)
	if err != nil {
		return nil, fmt.Errorf("getnfeeventxml: nfeID[%s]: %w", n.ID, err)
	}
	i := slices.IndexFunc(events, func(e emit.Event) bool { return e.ID == eventID })
	if i < 0 {
		return gen.GetNFeEventXML404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse(errorBody("evento não encontrado"))}, nil
	}

	e := events[i]
	conflict := func(msg string) gen.GetNFeEventXMLResponseObject {
		return gen.GetNFeEventXML409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errorBody(msg))}
	}
	switch {
	case e.Status != emit.EventRegistered:
		return conflict(fmt.Sprintf("o evento ainda não tem XML (situação %s)", e.Status)), nil
	case len(e.XML) == 0:
		// Registered by the consulta of the note: SEFAZ gave the
		// procEventoNFe to a round that lost the answer, and it will not
		// come again.
		return conflict("a SEFAZ confirmou o cancelamento pela consulta e não devolveu o XML do evento"), nil
	}
	return gen.GetNFeEventXML200ApplicationxmlResponse{
		Body:          bytes.NewReader(e.XML),
		ContentLength: int64(len(e.XML)),
	}, nil
}

// =============================================================================

// ownNFe returns the note when it is of the account rawAccount and the
// account belongs to the client of ctx.
func (s *server) ownNFe(ctx context.Context, rawAccount, rawID string) (emit.NFe, bool, error) {
	accountID, err := parseID(rawAccount)
	if err != nil {
		return emit.NFe{}, false, fmt.Errorf("ownnfe: %w", err)
	}
	id, err := parseID(rawID)
	if err != nil {
		return emit.NFe{}, false, fmt.Errorf("ownnfe: %w", err)
	}

	n, err := s.Emit.ForClient(ctx, client(ctx).ID, id)
	if errors.Is(err, emit.ErrNotFound) {
		return emit.NFe{}, false, nil
	}
	if err != nil {
		return emit.NFe{}, false, fmt.Errorf("ownnfe: nfeID[%s]: %w", id, err)
	}
	if n.AccountID != accountID {
		return emit.NFe{}, false, nil
	}
	return n, true, nil
}

// toNote turns the request into the note dfe builds. It is the only place
// that knows both shapes; the decimals are the only fields that can fail.
func toNote(r gen.NFeRequest) (dfe.NoteInput, dfe.Problems) {
	var problems dfe.Problems
	decimal := func(item int, field, s string) dfe.Decimal {
		d, err := dfe.ParseDecimal(s, 4)
		if err != nil {
			problems = append(problems, fmt.Sprintf("item %d: %s: %v", item, field, err))
		}
		return d
	}

	n := dfe.NoteInput{
		NatOp:    r.NatOp,
		Presence: r.Presence,
		Recipient: dfe.Recipient{
			CNPJ:    r.Recipient.Cnpj,
			Name:    r.Recipient.Name,
			IE:      r.Recipient.Ie,
			Email:   r.Recipient.Email,
			Address: toAddress(r.Recipient.Address),
		},
		DiscountCents:  r.DiscountCents,
		FreightCents:   r.FreightCents,
		InsuranceCents: r.InsuranceCents,
		OtherCents:     r.OtherCents,
		Transport: dfe.Transport{
			Mode:        r.Transport.Mode,
			CarrierCNPJ: r.Transport.CarrierCnpj,
			CarrierName: r.Transport.CarrierName,
			Volumes:     r.Transport.Volumes,
		},
		Extra: r.Extra,
	}

	if r.Items != nil {
		n.Items = make([]dfe.Item, len(r.Items))
	}
	for i, it := range r.Items {
		n.Items[i] = dfe.Item{
			Code:           it.Code,
			Description:    it.Description,
			GTIN:           it.Gtin,
			NCM:            it.Ncm,
			CEST:           it.Cest,
			CFOP:           it.Cfop,
			Unit:           it.Unit,
			Qty:            decimal(i+1, "quantidade", it.Qty),
			UnitPrice:      decimal(i+1, "preço unitário", it.UnitPrice),
			DiscountCents:  it.DiscountCents,
			FreightCents:   it.FreightCents,
			InsuranceCents: it.InsuranceCents,
			OtherCents:     it.OtherCents,
			Origin:         it.Origin,
			CSOSN:          it.Csosn,
			PISCST:         it.PisCst,
			COFINSCST:      it.CofinsCst,
		}
	}

	if r.Payments != nil {
		n.Payments = make([]dfe.Payment, len(r.Payments))
	}
	for i, p := range r.Payments {
		n.Payments[i] = dfe.Payment{Kind: p.Kind, Description: p.Description, AmountCents: p.AmountCents, Term: p.Term}
	}

	return n, problems
}

func toAddress(a gen.NFeAddress) dfe.Address {
	return dfe.Address{
		Street:     a.Street,
		Number:     a.Number,
		Complement: a.Complement,
		District:   a.District,
		CityCode:   a.CityCode,
		CityName:   a.CityName,
		UF:         a.Uf,
		CEP:        a.Cep,
		Phone:      a.Phone,
	}
}

func nfeView(n emit.NFe) gen.NFe {
	v := gen.NFe{
		Id:          n.ID.String(),
		Status:      gen.NFeStatus(n.Status),
		Reference:   n.Reference,
		Serie:       n.Serie,
		Numero:      n.Numero,
		Protocol:    n.Protocol,
		LastCstat:   n.LastCStat,
		LastMessage: n.LastMessage,
		TotalCents:  n.TotalCents,
		IssuedAt:    n.IssuedAt,
		Stuck:       n.Stuck,
		CancelStuck: n.CancelStuck,
		Seq:         n.Seq,
		CreatedAt:   n.CreatedAt,
	}
	if n.Key != "" {
		v.Key = &n.Key
	}
	return v
}
