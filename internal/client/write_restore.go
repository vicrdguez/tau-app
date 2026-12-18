package client

// RestoreSource pins the row supplying the draft and the receipt, if any,
// that this action may remove. The UI chooses the drawn or live row at the tap.
type RestoreSource struct {
	row   Pending
	start WriteID
}

// RefusedOnly restores a refused input without consuming its creation receipt.
// Desktop still uses that receipt for the conversation label.
func RefusedOnly(p Pending) RestoreSource {
	if p.Kind == "input" && p.CanOpenDraft {
		return RestoreSource{row: p}
	}
	return RestoreSource{}
}

// StartReceipt returns the first completed create for ref, or a zero row.
func (m *Model) StartReceipt(ref ConvRef) Pending {
	for _, p := range m.Outbox {
		if p.Kind == "create" && p.Started == ref && p.State == WriteDone {
			return p
		}
	}
	return Pending{}
}

// RefusedWithStart also consumes the matching creation receipt, if present.
// Call it on the tap's snapshot so a receipt arriving during save is not used.
func (m *Model) RefusedWithStart(p Pending) RestoreSource {
	s := RefusedOnly(p)
	if s.row.ID != "" {
		s.start = m.StartReceipt(p.Conv).ID
	}
	return s
}

// StartOnly restores the first message from the drawn creation receipt alone.
func StartOnly(p Pending) RestoreSource {
	if p.Kind == "create" && p.State == WriteDone {
		return RestoreSource{row: p, start: p.ID}
	}
	return RestoreSource{}
}

// Restore saves the selected input on the device before removing its outbox
// copies. The synchronous saver runs outside the model transaction. Once
// saved, removals commit separately in order, stopping at the first failure.
// A true saved result with an error means the device has the draft but some
// cleanup failed. Restore never sends or navigates.
func (c *Client) Restore(source RestoreSource, save func(InputWrite) error) (saved bool, err error) {
	if source.row.ID == "" || save == nil {
		return false, errWriteDraft
	}
	var in InputWrite
	var ok bool
	if source.row.Kind == "create" {
		in, ok = source.row.StartedDraft()
	} else {
		in, ok = source.row.InputDraft()
	}
	if !ok {
		return false, errWriteDraft
	}
	if err := save(in); err != nil {
		return false, err
	}
	if source.start != "" {
		if err := c.Forget(source.start); err != nil {
			return true, err
		}
	}
	if source.row.Kind == "input" {
		_, err := c.OpenDraft(source.row.ID)
		return true, err
	}
	return true, nil
}
