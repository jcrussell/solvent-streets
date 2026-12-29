package metric

// The catalog: every metric key, declared once. A row's subject says what a
// stored value is measured over (resource.Subject, a service producer, or ""
// for a city-wide census figure).
const (
	// PavedArea is paved area: a resource's city total, one highway class's
	// part of it, or the area inside one hex.
	PavedArea = "paved_area"
	// PavedShare is the paved proportion of one hex's area.
	PavedShare = "paved_share"
	// FeatureCount counts the features a city total or class covers.
	FeatureCount = "feature_count"
	// ParkingSpaces is estimated parking capacity, for parking subjects.
	ParkingSpaces = "parking_spaces"
	// DefaultDecayRate is a hex's road decay rate at no decay_rate override.
	DefaultDecayRate = "default_decay_rate"

	// RoadLength is the centerline length of the paved carriageways a roads
	// total or highway class covers.
	RoadLength = "road_length"
	// UnpavedLength is the centerline length of the roads a roads total
	// leaves out because their surface is not paved.
	UnpavedLength = "unpaved_length"
	// MeanWidth is the width those carriageways are buffered to, averaged by
	// length; MeanTagWidth is the same average of the widths their tags
	// alone imply, so the two differ only where the city has measured widths.
	MeanWidth    = "mean_width"
	MeanTagWidth = "mean_tag_width"
	// The Width...Length keys split RoadLength by where each road's width
	// comes from (resource.WidthSource); what they leave is left to tags.
	WidthReadLength  = "width_read_length"
	WidthNameLength  = "width_name_length"
	WidthNearLength  = "width_near_length"
	WidthClassLength = "width_class_length"
	WidthPriorLength = "width_prior_length"
	// WidthLocalShare is the part of a hex's carriageway length whose width
	// rests on a measurement of the street or of streets near it.
	WidthLocalShare = "width_local_share"
	// WidthReadCount is how many carriageways have their own measured width,
	// and WidthSampleCount how many of those were drawn as a sample of the
	// city (their reading stands for street beyond itself).
	WidthReadCount   = "width_read_count"
	WidthSampleCount = "width_sample_count"
	// WidthIncidentalCount is how many of the measured carriageways are beside
	// a sample: no sampled street themselves, of a highway value and
	// direction that has sampled streets.
	WidthIncidentalCount = "width_incidental_count"
	// The WidthRead... quantiles describe the measured widths class means
	// are taken from: every reading but the incidental ones. The
	// WidthIncidental... quantiles describe the incidental ones: streets a
	// sample's imagery happened to show.
	WidthReadP10          = "width_read_p10"
	WidthReadP25          = "width_read_p25"
	WidthReadMedian       = "width_read_median"
	WidthReadP75          = "width_read_p75"
	WidthReadP90          = "width_read_p90"
	WidthIncidentalP10    = "width_incidental_p10"
	WidthIncidentalP25    = "width_incidental_p25"
	WidthIncidentalMedian = "width_incidental_median"
	WidthIncidentalP75    = "width_incidental_p75"
	WidthIncidentalP90    = "width_incidental_p90"

	// ParkingSpacesTagged is the part of a parking total's ParkingSpaces
	// that mappers counted (a capacity tag), the rest being estimated from
	// lot area.
	ParkingSpacesTagged = "parking_spaces_tagged"
	// ParkingLotCount counts the parking features inside the boundary: a
	// parking total's (class "") or one kind's (resource.ParkingKind).
	// ParkingLotArea is one kind's pavement at ground level.
	ParkingLotCount = "parking_lot_count"
	ParkingLotArea  = "parking_lot_area"
	// The ParkingLotArea... quantiles describe how large a parking total's
	// surface lots are, lot by lot.
	ParkingLotAreaP10    = "parking_lot_area_p10"
	ParkingLotAreaP25    = "parking_lot_area_p25"
	ParkingLotAreaMedian = "parking_lot_area_median"
	ParkingLotAreaP75    = "parking_lot_area_p75"
	ParkingLotAreaP90    = "parking_lot_area_p90"

	// SidewalkLength is the centerline length of the sidewalks a sidewalks
	// total covers.
	SidewalkLength = "sidewalk_length"

	// TurnoutS is the turnout a service run's stored times include.
	TurnoutS = "turnout_s"
	// FireResponseS is a hex's fire response time.
	FireResponseS = "fire_response_s"

	// Population, HousingUnits and PopulationDensity are the census
	// apportionment's per-hex figures.
	Population        = "population"
	HousingUnits      = "housing_units"
	PopulationDensity = "population_density"

	// MaintainedArea, MaintainedShare and Year1Need are derived by the
	// dashboard over the toggled resources. MaintainedArea and MaintainedShare sum each resource's
	// stored PavedArea and PavedShare, so overlaps count once per resource;
	// the stored values of the combined subject are the footprint, where
	// they count once.
	MaintainedArea  = "maintained_area"
	MaintainedShare = "maintained_share"
	Year1Need       = "year1_need"
)

func init() {
	for _, d := range []Def{
		{PavedArea, UnitSquareMeters, Both,
			"Paved area: a resource's city total (class '' or one highway class) or the area inside one hex"},
		{PavedShare, UnitShare, Hex,
			"Paved proportion of the hex's clipped area, 0..1"},
		{FeatureCount, UnitCount, City,
			"Features a resource's city total or highway class covers"},
		{ParkingSpaces, UnitCount, Both,
			"Estimated parking capacity (OSM capacity tags, else lot area over a per-space constant): a parking total's (class ''), one kind of parking's part of it, or the spaces in one hex; parking subjects only"},
		{ParkingSpacesTagged, UnitCount, City,
			"The part of a parking total's parking_spaces that comes from capacity tags rather than lot area"},
		{ParkingLotCount, UnitCount, City,
			"Parking features whose center lies inside the city boundary: a parking total's (class '') or one kind's"},
		{ParkingLotArea, UnitSquareMeters, City,
			"One kind of parking's pavement at ground level inside the boundary: each feature's own footprint, so kinds drawn over one another count that ground once each"},
		{ParkingLotAreaP10, UnitSquareMeters, City,
			"10th percentile of the ground area of the surface lots (parking=surface or no parking value) whose center lies inside the boundary, lot by lot"},
		{ParkingLotAreaP25, UnitSquareMeters, City, "25th percentile of the same areas"},
		{ParkingLotAreaMedian, UnitSquareMeters, City, "Median of the same areas"},
		{ParkingLotAreaP75, UnitSquareMeters, City, "75th percentile of the same areas"},
		{ParkingLotAreaP90, UnitSquareMeters, City, "90th percentile of the same areas"},
		{DefaultDecayRate, UnitPerYear, Hex,
			"The hex's road decay rate per year at no decay_rate override: its road classes' default rates blended by area; roads:city only"},
		{RoadLength, UnitMeters, City,
			"Centerline length of the paved carriageways a roads city total (class '') or highway class covers; roads subjects only"},
		{UnpavedLength, UnitMeters, City,
			"Centerline length inside the city boundary of the roads of an unpaved surface, which road_length and paved_area leave out; roads subjects only"},
		{MeanWidth, UnitMeters, Both,
			"Length-weighted mean of the width those carriageways are buffered to; per hex, of the carriageway in the hex"},
		{MeanTagWidth, UnitMeters, City,
			"Length-weighted mean of the width their tags alone imply; equals mean_width for a class left to its tags"},
		{WidthReadLength, UnitMeters, City,
			"Length of carriageway whose width is its own measured width"},
		{WidthNameLength, UnitMeters, City,
			"Length whose width is the mean of measured roads of the same name, class and direction"},
		{WidthNearLength, UnitMeters, City,
			"Length whose width is the mean of the nearest measured roads of its class and direction"},
		{WidthClassLength, UnitMeters, City,
			"Length whose width is the city's measured mean for its class and direction, shrunk toward the cross-city mean"},
		{WidthPriorLength, UnitMeters, City,
			"Length whose width is the cross-city mean alone: the city measured no road of its class and direction"},
		{WidthLocalShare, UnitShare, Hex,
			"Part of the hex's carriageway length whose width is its own measured width, or the mean of measured roads of the same name or of the nearest measured roads, 0..1; stored only where some road of the city is measured so"},
		{WidthReadCount, UnitCount, City,
			"Carriageways with their own measured width"},
		{WidthSampleCount, UnitCount, City,
			"Those of them drawn as a sample of the city: the reading stands for street beyond itself"},
		{WidthIncidentalCount, UnitCount, City,
			"Those of them beside a sample: not sampled, of a highway value and direction that has sampled streets, so no part of its class mean"},
		{WidthReadP10, UnitMeters, City,
			"10th percentile of the measured widths class means are taken from (every reading but the incidental ones), each weighted by the street it stands for, its own length when it stands for no more: the width a tenth of that weight is at or under"},
		{WidthReadP25, UnitMeters, City, "25th percentile of the same widths"},
		{WidthReadMedian, UnitMeters, City, "Median of the same widths"},
		{WidthReadP75, UnitMeters, City, "75th percentile of the same widths"},
		{WidthReadP90, UnitMeters, City, "90th percentile of the same widths"},
		{WidthIncidentalP10, UnitMeters, City,
			"10th percentile, by length, of the incidental measured widths: streets a sample's imagery happened to show"},
		{WidthIncidentalP25, UnitMeters, City, "25th percentile of the same widths"},
		{WidthIncidentalMedian, UnitMeters, City, "Median of the same widths"},
		{WidthIncidentalP75, UnitMeters, City, "75th percentile of the same widths"},
		{WidthIncidentalP90, UnitMeters, City, "90th percentile of the same widths"},
		{SidewalkLength, UnitMeters, City,
			"Centerline length of the sidewalks inside the city boundary; sidewalks subjects only"},
		{TurnoutS, UnitSeconds, City,
			"The turnout time a service run's stored response times include; subject is the service producer"},
		{FireResponseS, UnitSeconds, Hex,
			"Turnout plus travel time from the nearest fire station over the road network"},
		{Population, UnitCount, Hex,
			"2020 Census population apportioned to the hex by block area overlap"},
		{HousingUnits, UnitCount, Hex,
			"2020 Census housing units apportioned to the hex by block area overlap"},
		{PopulationDensity, UnitPerSquareMeter, Hex,
			"Residents per square meter of the hex's clipped area"},
		{MaintainedArea, UnitSquareMeters, Derived,
			"The toggled resources' paved area inside the hex, summed per resource as the forecast prices them"},
		{MaintainedShare, UnitShare, Derived,
			"The toggled resources' share of the hex's clipped area, summed per resource and capped at 1"},
		{Year1Need, UnitDollars, Derived,
			"Each toggled resource's year-1 need split by the hex's part of its area"},
	} {
		Register(d)
	}
}
