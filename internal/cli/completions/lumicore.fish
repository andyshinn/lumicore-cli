# fish completion for lumicore.
function __lumicore_complete
    set -l words (commandline -opc)
    set -l current (commandline -ct)
    for line in (command lumicore __complete $words[2..-1] "+$current" 2>/dev/null)
        if test "$line" != :files
            echo $line
        else if string match -qr -- '^-.*=' $current
            set -l before (string replace -r -- '=.*' '=' $current)
            for path in (__fish_complete_path (string replace -r -- '^[^=]*=' '' $current))
                echo $before$path
            end
        else
            __fish_complete_path $current
        end
    end
end
complete -c lumicore -f -a '(__lumicore_complete)'
