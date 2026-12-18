// Package all registers every reader model. Import it for side effects:
//
//	import _ "github.com/Nikhils-G/rashomon/models/all"
package all

import (
	_ "github.com/Nikhils-G/rashomon/models/bash"
	_ "github.com/Nikhils-G/rashomon/models/compose"
	_ "github.com/Nikhils-G/rashomon/models/dockerrun"
	_ "github.com/Nikhils-G/rashomon/models/nodeenv"
	_ "github.com/Nikhils-G/rashomon/models/npmdotenv"
	_ "github.com/Nikhils-G/rashomon/models/pydotenv"
	_ "github.com/Nikhils-G/rashomon/models/systemd"
)
