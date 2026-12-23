package acpwire

// The project friction methods (ML-09): driver-only reads over the receiving
// child's own project, served without selecting, starting or resuming a
// session. A viewer is refused both methods.
const (
	MethodProjectFriction        = "project/friction"
	MethodProjectFrictionExample = "project/friction_example"
)
