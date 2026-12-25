package protocol

/*
OpInfo asks for the state of the server, see Info.
*/
const OpInfo Op = 81

/*
Info asks for the state of the server. The reply is pairs of a name and a
value as text, see Reply.Pairs. Later versions may add names.
*/
type Info struct{}

func (Info) Op() Op { return OpInfo }

func (Info) encode(*Encoder) {}

func (Info) validate() error {
	return nil
}
