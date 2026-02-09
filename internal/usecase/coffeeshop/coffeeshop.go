package coffeeshop

import (
	"context"
	"github.com/ajaibid/coin-common-golang/logger"
	metric "github.com/rcrowley/go-metrics"
	"sync"
	"sync/atomic"
	"time"

	entity "gopher-cafe/internal/entity/coffeeshop"
)

type CoffeeshopUsecase struct {
	totalRequests int64
	totalOrders   int64
	metrics       metric.Histogram
	equipmentLock sync.Map
}

func (u *CoffeeshopUsecase) initEquipmentLocks() {
	u.equipmentLock.Store(entity.EquipEspressoMachine, make(chan struct{}, 2))
	u.equipmentLock.Store(entity.EquipGrinder, make(chan struct{}, 1))
	u.equipmentLock.Store(entity.EquipMilkSteamer, make(chan struct{}, 1))
	u.equipmentLock.Store(entity.EquipBlender, make(chan struct{}, 1))
	u.equipmentLock.Store(entity.EquipWhisk, make(chan struct{}, 2))
}

func NewCoffeeshopUsecase(metrics metric.Histogram) *CoffeeshopUsecase {
	u := &CoffeeshopUsecase{}
	u.metrics = metrics
	u.initEquipmentLocks()
	return u
}

func (u *CoffeeshopUsecase) ExecuteBrew(ctx context.Context, orders []entity.Order, baristas int) []entity.OrderResult {
	atomic.AddInt64(&u.totalRequests, 1)

	results := make([]entity.OrderResult, 0, len(orders))
	resultsChan := make(chan entity.OrderResult, len(orders))
	orderChan := make(chan entity.Order, len(orders))

	var wg sync.WaitGroup

	for i := 0; i < baristas; i++ {
		wg.Add(1)
		go func(baristaID int) {
			defer wg.Done()
			for order := range orderChan {
				logger.Infof("Barista %d processing order %d", baristaID, order.ID)
				result := u.processOrder(ctx, order)
				resultsChan <- result
			}
		}(i)
	}

	go func() {
		for _, order := range orders {
			logger.Infof("Enqueuing order %d - %v", order.ID, order.Drink)
			orderChan <- order
			atomic.AddInt64(&u.totalOrders, 1)
		}
		close(orderChan)
	}()

	go func() {
		wg.Wait()
		logger.Info("All baristas have completed their work")
		close(resultsChan)
	}()

	for result := range resultsChan {
		results = append(results, result)
	}

	return results
}

func (u *CoffeeshopUsecase) processOrder(ctx context.Context, order entity.Order) entity.OrderResult {
	recipe := entity.Recipes[order.Drink]
	res := entity.OrderResult{OrderID: order.ID}

	for _, step := range recipe {
		select {
		case <-ctx.Done():
			logger.Errorf("Order %d deadline: %v", order.ID, ctx.Err())
			return res
		default:
			equipmentSemaphore, ok := u.equipmentLock.Load(step.Equipment)
			if !ok {
				logger.Errorf("Equipment semaphore not found for equipment: %v", step.Equipment)
			}
			sem := equipmentSemaphore.(chan struct{})

			sem <- struct{}{}

			startStep := time.Now().UnixMilli()
			time.Sleep(step.Duration)
			endStep := time.Now().UnixMilli()

			res.Steps = append(res.Steps, entity.StepExecution{
				Equipment:   step.Equipment,
				StartTimeMs: startStep,
				EndTimeMs:   endStep,
			})

			<-sem

			logger.Infof("Order %d, repice %d,  step %d, completed in %d ms",
				order.ID, order.Drink, step.Equipment, endStep-startStep)
		}
	}

	u.recordOrderStats(res)

	return res
}

func (u *CoffeeshopUsecase) recordOrderStats(res entity.OrderResult) {
	var totalDuration int64
	atomic.AddInt64(&u.totalOrders, 1)
	if len(res.Steps) > 0 {
		duration := res.Steps[len(res.Steps)-1].EndTimeMs - res.Steps[0].StartTimeMs
		totalDuration += duration
	}
	u.metrics.Update(totalDuration)
}

func (u *CoffeeshopUsecase) GetStats() (int64, int64, int64) {
	p90 := int64(u.metrics.Snapshot().Percentile(0.9))
	logger.Infof("GetStats called: totalRequests=%d, totalOrders=%d, p90=%d", atomic.LoadInt64(&u.totalRequests), atomic.LoadInt64(&u.totalOrders), p90)
	return atomic.LoadInt64(&u.totalRequests),
		atomic.LoadInt64(&u.totalOrders),
		atomic.LoadInt64(&p90)
}
