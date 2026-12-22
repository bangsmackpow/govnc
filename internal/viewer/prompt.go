package viewer

import (
	"errors"

	"github.com/bangsmackpow/govnc/internal/rfb"
)

type promptKind int

const (
	promptPassword promptKind = iota
	promptCredentials
	promptCertificate
)

type promptRequest struct {
	kind     promptKind
	info     rfb.CertificateInfo
	response chan promptResponse
	abort    <-chan struct{}
}

type promptResponse struct {
	username string
	password string
	accepted bool
	canceled bool
}

var errPromptCanceled = errors.New("connection canceled")

// askPrompt posts an interactive prompt to the UI goroutine and waits for the
// answer. It is only called from the connection goroutine.
func (v *viewer) askPrompt(kind promptKind, info rfb.CertificateInfo, abort <-chan struct{}) (promptResponse, error) {
	req := promptRequest{
		kind:     kind,
		info:     info,
		response: make(chan promptResponse, 1),
		abort:    abort,
	}
	select {
	case v.promptCh <- req:
	case <-abort:
		return promptResponse{}, errPromptCanceled
	case <-v.done:
		return promptResponse{}, errPromptCanceled
	}
	v.invalidate()
	select {
	case resp := <-req.response:
		return resp, nil
	case <-abort:
		return promptResponse{}, errPromptCanceled
	case <-v.done:
		return promptResponse{}, errPromptCanceled
	}
}

// drainPrompts is called on the UI goroutine before each frame.
func (v *viewer) drainPrompts() {
	for {
		select {
		case req := <-v.promptCh:
			if v.promptReq != nil {
				select {
				case req.response <- promptResponse{canceled: true}:
				default:
				}
				continue
			}
			v.promptReq = &req
			v.promptJustOpened = true
			v.toolsMenuOpen = false
			v.sendKeysMenuOpen = false
			v.aboutOpen = false
			v.promptUserEditor.SetText("")
			v.promptPasswordEditor.SetText("")
			v.promptUserEditor.SingleLine = true
			v.promptPasswordEditor.SingleLine = true
			v.promptPasswordEditor.Mask = '•'
		default:
			return
		}
	}
}

func (v *viewer) answerPrompt(resp promptResponse) {
	req := v.promptReq
	if req == nil {
		return
	}
	v.promptReq = nil
	v.promptJustOpened = false
	select {
	case req.response <- resp:
	default:
	}
}
