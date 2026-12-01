import { Toast as RadixToast } from 'radix-ui';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Toast } from './Toast';
import { ErrorAlert } from '../ui/ErrorAlert';

const message = 'preceding DH attempt 123456 (list/push) requires verified completion evidence';

function renderToast(type: 'error' | 'success' = 'error', onOpenChange = vi.fn()) {
  render(
    <RadixToast.Provider duration={5000}>
      <Toast type={type} message={message} open onOpenChange={onOpenChange} />
      <RadixToast.Viewport />
    </RadixToast.Provider>,
  );
  return onOpenChange;
}

function stubClipboard() {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
  return writeText;
}

afterEach(() => vi.useRealTimers());

describe('copyable errors', () => {
  it.each([
    ['toast', () => renderToast()],
    ['inline alert', () => render(<ErrorAlert message={message} />)],
  ])('copies the full selectable text from a %s', async (_name, showError) => {
    const writeText = stubClipboard();
    showError();
    expect(screen.getByText(message)).toHaveClass('select-text');

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Copy error message' }));
      await Promise.resolve();
    });
    expect(writeText).toHaveBeenCalledWith(message);
  });

  it('keeps an error open instead of auto-dismissing it', () => {
    vi.useFakeTimers();
    const close = renderToast('error');
    act(() => vi.advanceTimersByTime(5001));
    expect(close).not.toHaveBeenCalled();
  });

  it('does not start a swipe while selecting the text', () => {
    renderToast();
    const root = screen.getByText(message).closest('li')!;
    root.setPointerCapture = vi.fn();
    fireEvent.pointerDown(root, { button: 0, clientX: 0, clientY: 0, pointerId: 1, pointerType: 'mouse' });
    fireEvent.pointerMove(root, { clientX: 20, clientY: 0, pointerId: 1, pointerType: 'mouse' });
    expect(root).not.toHaveAttribute('data-swipe', 'start');
    expect(root.setPointerCapture).not.toHaveBeenCalled();
  });

  it('still allows Escape to dismiss an error', () => {
    const close = renderToast();
    fireEvent.keyDown(screen.getByText(message).closest('li')!, { key: 'Escape' });
    expect(close).toHaveBeenCalledExactlyOnceWith(false);
  });

  it.each(['error', 'success'] as const)('closes a %s toast exactly once', (type) => {
    const close = renderToast(type);
    fireEvent.click(screen.getByRole('button', { name: 'Close notification' }));
    expect(close).toHaveBeenCalledExactlyOnceWith(false);
  });

  it('keeps non-error toast dismissal unchanged', () => {
    vi.useFakeTimers();
    const close = renderToast('success');
    expect(screen.queryByRole('button', { name: 'Copy error message' })).not.toBeInTheDocument();
    act(() => vi.advanceTimersByTime(5001));
    expect(close).toHaveBeenCalledExactlyOnceWith(false);
  });
});
