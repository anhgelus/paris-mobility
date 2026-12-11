package prim

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"anhgelus.world/paris-mobility/backend/internal"
	"anhgelus.world/paris-mobility/backend/proto"
)

type ref struct {
	Value string `json:"value"`
}

type stop struct {
	RecordedAt string `json:"RecordedAtTime"`
	Ref        ref
	Journey    journey `json:"MonitoredVehicleJourney"`
}

type journey struct {
	LineRef        ref
	DirectionName  []ref
	Monitored      monitored `json:"MonitoredCall"`
	VehicleFeature []string  `json:"VehicleFeatureRef"`
}

type monitored struct {
	IsStopped          bool `json:"VehicleAtStop"`
	DestinationDisplay []ref
	ArrivalTime        *string `json:"ExpectedArrivalTime"`
	DepartureTime      *string `json:"ExpectedDepartureTime"`
	Status             string  `json:"DepartureStatus"`
}

func (c *Client) Monitoring(ctx context.Context, zda string) ([]proto.StopMonitoring, bool, error) {
	got, ok := c.Cache.Stop(zda)
	if ok {
		internal.Logger(ctx).Debug("from cache", "zda", zda)
		return got, false, nil
	}
	var v struct {
		Siri struct {
			ServiceDelivery struct {
				StopMonitoringDelivery []struct {
					Stops []stop `json:"MonitoredStopVisit"`
				}
			}
		}
	}
	err := c.do(ctx, "stop-monitoring?MonitoringRef=STIF%3AStopArea%3ASP%3A"+zda+"%3A", &v)
	if err != nil {
		return nil, false, err
	}
	if len(v.Siri.ServiceDelivery.StopMonitoringDelivery) == 0 {
		return nil, false, proto.ErrInvalidRequest{Reason: "stop not found"}
	}
	visits := v.Siri.ServiceDelivery.StopMonitoringDelivery[0].Stops
	res := make([]proto.StopMonitoring, 0, len(visits))
	for _, stop := range visits {
		journey := stop.Journey
		if journey.Monitored.ArrivalTime == nil && journey.Monitored.DepartureTime == nil {
			return nil, false, errors.New("arrival time and departure time are absent")
		}
		if journey.Monitored.ArrivalTime != nil && len(*journey.Monitored.ArrivalTime) == 0 {
			slog.Warn("arrival time is empty, skipping")
			continue
		}
		if journey.Monitored.DepartureTime != nil && len(*journey.Monitored.DepartureTime) == 0 {
			slog.Warn("departure time is empty, skipping")
			continue
		}
		var t time.Time
		if journey.Monitored.ArrivalTime != nil {
			t, err = time.Parse(time.RFC3339, *journey.Monitored.ArrivalTime)
		} else {
			t, err = time.Parse(time.RFC3339, *journey.Monitored.DepartureTime)
		}
		if err != nil {
			return nil, false, err
		}
		if t.Before(time.Now()) {
			continue
		}
		dest := make([]string, 0, len(journey.Monitored.DestinationDisplay))
		for _, s := range journey.Monitored.DestinationDisplay {
			dest = append(dest, s.Value)
		}
		var fs []proto.Feature
		for _, f := range journey.VehicleFeature {
			switch f {
			case "shortTrain":
				fs = append(fs, proto.FeatureShortTrain)
			case "longTrain":
				fs = append(fs, proto.FeatureLongTrain)
			default:
				return nil, false, errors.New("unknown vehicle feature: " + f)
			}
		}
		var status proto.Status
		switch journey.Monitored.Status {
		case "onTime":
			status = proto.StatusOnTime
		case "early":
			status = proto.StatusEarly
		case "delayed":
			status = proto.StatusDelayed
		case "cancelled":
			status = proto.StatusCancelled
		case "missed":
			status = proto.StatusMissed
		case "arrived":
			status = proto.StatusArrived
		case "departed":
			status = proto.StatusDeparted
		case "notExpected":
			status = proto.StatusNotExpected
		default:
			return nil, false, errors.New("unknown status: " + journey.Monitored.Status)
		}
		res = append(res, proto.StopMonitoring{
			Line:           strings.Split((journey.LineRef.Value), ":")[3],
			IsStopped:      journey.Monitored.IsStopped,
			Destination:    dest,
			Time:           uint64(t.Unix()),
			Status:         status,
			VehicleFeature: fs,
		})
	}
	slices.SortFunc(res, func(a, b proto.StopMonitoring) int {
		cmp := strings.Compare(a.Destination[0], b.Destination[0])
		if cmp != 0 {
			return cmp
		}
		return int(int64(a.Time) - int64(b.Time))
	})
	return res, true, nil
}
