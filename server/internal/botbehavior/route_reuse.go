package botbehavior

// A query identity is local to one base field in one decision. It contains
// every reachable input; projected fields/clones never inherit its audit/cache.
type RouteQueryIdentity struct {
	Start, Blocked                Cell
	Name, Prefer                  string
	X, Y                          float64
	Speed, Power                  int
	Seed, InitialMask             uint64
	AvoidBlocked                  bool
	MaxTravelUS, NowUS, HorizonUS int64
}

type RouteQueryRecord struct {
	Identity RouteQueryIdentity
	Labels   int
	Reused   bool
}

type decisionRouteReuse struct {
	identity  RouteQueryIdentity
	routes    []routeNode
	populated bool
}
