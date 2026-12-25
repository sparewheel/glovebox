package protocol

/*
OpAuth proves that the client knows the server's password, see Auth.
*/
const OpAuth Op = 80

/*
MaxPassword is the longest password in bytes.
*/
const MaxPassword = 1024

/*
Auth sends the password. A server that has one answers every other command
with StatusUnauthorized until then, and closes the connection after a wrong
password. A server without a password accepts any.
*/
type Auth struct {
	Password string
}

func (Auth) Op() Op { return OpAuth }

func (r Auth) encode(e *Encoder) {
	e.PutString(r.Password)
}

func (r Auth) validate() error {
	if len(r.Password) == 0 || len(r.Password) > MaxPassword {
		return newError(StatusBadRequest, "password must be 1 to %d bytes long", MaxPassword)
	}

	return nil
}
